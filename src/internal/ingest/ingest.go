// Package ingest loads the canonical data/animals.json into the (encrypted)
// store. It is the Go equivalent of scripts/seed_db.py; the Python one produces
// an unencrypted DB for Phase-1 testing, this one writes through the store so the
// file is Adiantum-encrypted and totemd can open it.
package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"

	"github.com/Niklasvdm/TotemAppIT/internal/store"
)

// langs is the fixed set of languages carried per animal/trait.
var langs = []string{"nl", "it", "en"}

// SourceAnimal mirrors one record in data/animals.json.
type SourceAnimal struct {
	Slug     string   `json:"slug"`
	NL       string   `json:"nl"`
	IT       string   `json:"it"`
	EN       string   `json:"en"`
	Alt      string   `json:"alt"`
	DescNL   string   `json:"desc_nl"`
	DescIT   string   `json:"desc_it"`
	DescEN   string   `json:"desc_en"`
	TraitsNL []string `json:"traits_nl"`
	TraitsIT []string `json:"traits_it"`
	TraitsEN []string `json:"traits_en"`
}

// Stats summarises what was loaded.
type Stats struct {
	Animals, Traits, Links int
}

// LoadFile reads animals.json at path and loads it into s. When force is false
// it refuses to run against a non-empty catalogue.
func LoadFile(ctx context.Context, s *store.Store, path string, force bool) (Stats, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Stats{}, fmt.Errorf("read %s: %w", path, err)
	}
	var animals []SourceAnimal
	if err := json.Unmarshal(raw, &animals); err != nil {
		return Stats{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return Load(ctx, s.DB, animals, force)
}

// Load inserts animals into db in a single transaction. With force it first
// clears the catalogue tables; without it, it errors if any animal exists.
func Load(ctx context.Context, db *sql.DB, animals []SourceAnimal, force bool) (Stats, error) {
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM animal`).Scan(&count); err != nil {
		return Stats{}, fmt.Errorf("count animals: %w", err)
	}
	if count > 0 && !force {
		return Stats{}, fmt.Errorf("catalogue already has %d animals (pass force to replace)", count)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Stats{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit

	if force {
		// ON DELETE CASCADE clears the dependent tables from animal/trait.
		for _, t := range []string{"animal", "trait"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+t); err != nil {
				return Stats{}, fmt.Errorf("clear %s: %w", t, err)
			}
		}
	}

	traitID := make(map[string]int64) // key_nl -> id, deduplicated
	st := Stats{}

	for _, a := range animals {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO animal(slug, name_nl, alt_names, source_url) VALUES (?, ?, ?, ?)`,
			a.Slug, a.NL, a.Alt, "")
		if err != nil {
			return Stats{}, fmt.Errorf("insert animal %s: %w", a.Slug, err)
		}
		aid, _ := res.LastInsertId()
		st.Animals++

		names := map[string]string{"nl": a.NL, "it": a.IT, "en": a.EN}
		descs := map[string]string{"nl": a.DescNL, "it": a.DescIT, "en": a.DescEN}
		for _, lg := range langs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO translation(animal_id, lang, name, description) VALUES (?, ?, ?, ?)`,
				aid, lg, names[lg], descs[lg]); err != nil {
				return Stats{}, fmt.Errorf("insert translation %s/%s: %w", a.Slug, lg, err)
			}
		}

		for i, key := range a.TraitsNL {
			tid, ok := traitID[key]
			if !ok {
				r, err := tx.ExecContext(ctx, `INSERT INTO trait(key_nl) VALUES (?)`, key)
				if err != nil {
					return Stats{}, fmt.Errorf("insert trait %q: %w", key, err)
				}
				tid, _ = r.LastInsertId()
				traitID[key] = tid
				st.Traits++

				vals := map[string]string{"nl": key, "it": at(a.TraitsIT, i), "en": at(a.TraitsEN, i)}
				for _, lg := range langs {
					if _, err := tx.ExecContext(ctx,
						`INSERT INTO trait_translation(trait_id, lang, value) VALUES (?, ?, ?)`,
						tid, lg, vals[lg]); err != nil {
						return Stats{}, fmt.Errorf("insert trait_translation %q/%s: %w", key, lg, err)
					}
				}
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO animal_trait(animal_id, trait_id) VALUES (?, ?)`, aid, tid); err != nil {
				return Stats{}, fmt.Errorf("link %s/%q: %w", a.Slug, key, err)
			}
			st.Links++
		}
	}

	if err := tx.Commit(); err != nil {
		return Stats{}, fmt.Errorf("commit: %w", err)
	}
	return st, nil
}

// MergeFile reads animals.json at path and merges it into s (see Merge).
func MergeFile(ctx context.Context, s *store.Store, path string) (Stats, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Stats{}, fmt.Errorf("read %s: %w", path, err)
	}
	var animals []SourceAnimal
	if err := json.Unmarshal(raw, &animals); err != nil {
		return Stats{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return Merge(ctx, s.DB, animals)
}

// Merge idempotently upserts animals by slug WITHOUT clearing the catalogue, so
// it is the safe way to add or edit animals on a live database: existing animal
// ids are preserved, so community reports (report.animal_id) survive — unlike a
// force reload, which DELETEs every animal and cascade-wipes reports.
//
// Per animal it upserts the row + translations, then rebuilds that one animal's
// trait links. Finally it prunes traits no animal references any more.
func Merge(ctx context.Context, db *sql.DB, animals []SourceAnimal) (Stats, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Stats{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit

	st := Stats{}
	for _, a := range animals {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO animal(slug, name_nl, alt_names, source_url) VALUES (?, ?, ?, '')
			 ON CONFLICT(slug) DO UPDATE SET name_nl = excluded.name_nl, alt_names = excluded.alt_names`,
			a.Slug, a.NL, a.Alt); err != nil {
			return Stats{}, fmt.Errorf("upsert animal %s: %w", a.Slug, err)
		}
		var aid int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM animal WHERE slug = ?`, a.Slug).Scan(&aid); err != nil {
			return Stats{}, fmt.Errorf("resolve animal %s: %w", a.Slug, err)
		}
		st.Animals++

		names := map[string]string{"nl": a.NL, "it": a.IT, "en": a.EN}
		descs := map[string]string{"nl": a.DescNL, "it": a.DescIT, "en": a.DescEN}
		for _, lg := range langs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO translation(animal_id, lang, name, description) VALUES (?, ?, ?, ?)
				 ON CONFLICT(animal_id, lang) DO UPDATE SET name = excluded.name, description = excluded.description`,
				aid, lg, names[lg], descs[lg]); err != nil {
				return Stats{}, fmt.Errorf("upsert translation %s/%s: %w", a.Slug, lg, err)
			}
		}

		// Rebuild this animal's trait links (scoped to one animal_id; does not
		// touch reports, which reference animal not animal_trait).
		if _, err := tx.ExecContext(ctx, `DELETE FROM animal_trait WHERE animal_id = ?`, aid); err != nil {
			return Stats{}, fmt.Errorf("clear links %s: %w", a.Slug, err)
		}
		for i, key := range a.TraitsNL {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO trait(key_nl) VALUES (?) ON CONFLICT(key_nl) DO NOTHING`, key); err != nil {
				return Stats{}, fmt.Errorf("upsert trait %q: %w", key, err)
			}
			var tid int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM trait WHERE key_nl = ?`, key).Scan(&tid); err != nil {
				return Stats{}, fmt.Errorf("resolve trait %q: %w", key, err)
			}
			vals := map[string]string{"nl": key, "it": at(a.TraitsIT, i), "en": at(a.TraitsEN, i)}
			for _, lg := range langs {
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO trait_translation(trait_id, lang, value) VALUES (?, ?, ?)
					 ON CONFLICT(trait_id, lang) DO UPDATE SET value = excluded.value`,
					tid, lg, vals[lg]); err != nil {
					return Stats{}, fmt.Errorf("upsert trait_translation %q/%s: %w", key, lg, err)
				}
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO animal_trait(animal_id, trait_id) VALUES (?, ?)`, aid, tid); err != nil {
				return Stats{}, fmt.Errorf("link %s/%q: %w", a.Slug, key, err)
			}
			st.Links++
		}
	}

	// Drop traits no animal references any more (keeps the trait cloud clean).
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM trait WHERE id NOT IN (SELECT trait_id FROM animal_trait)`); err != nil {
		return Stats{}, fmt.Errorf("prune orphan traits: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return Stats{}, fmt.Errorf("commit: %w", err)
	}
	return st, nil
}

// LoadImages reads data/images/attributions.json ({slug: {author, license,
// source_url}}) and records image metadata on the matching animals. It sets
// image_path to "<slug>.webp" (the file the image endpoint serves). Returns the
// number of animals updated. A missing file is not an error (returns 0).
func LoadImages(ctx context.Context, db *sql.DB, attributionsPath string) (int, error) {
	raw, err := os.ReadFile(attributionsPath)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", attributionsPath, err)
	}
	var attrs map[string]struct {
		Author    string `json:"author"`
		License   string `json:"license"`
		SourceURL string `json:"source_url"`
	}
	if err := json.Unmarshal(raw, &attrs); err != nil {
		return 0, fmt.Errorf("parse %s: %w", attributionsPath, err)
	}

	updated := 0
	for slug, a := range attrs {
		// The slug becomes "<slug>.webp", the file name the image endpoint serves.
		// The data is trusted project data today, so a bad slug is not expected; this
		// is defence in depth against a future untrusted attributions source that
		// could smuggle in a path (traversal or an absolute path).
		if !safeSlugFragment(slug) {
			continue
		}
		res, err := db.ExecContext(ctx,
			`UPDATE animal SET image_path = ?, image_author = ?, image_license = ?, image_source = ? WHERE slug = ?`,
			slug+".webp", a.Author, a.License, a.SourceURL, slug)
		if err != nil {
			return updated, fmt.Errorf("set image for %s: %w", slug, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updated++
		}
	}
	return updated, nil
}

// safeSlugFragment reports whether slug is safe to splice into a file path as a
// path fragment: non-empty, with no path separators, no NUL and no ".." sequence
// that could escape the image directory. Kept import-free (a simple scan) to stay
// within the package's tight import set.
func safeSlugFragment(slug string) bool {
	if slug == "" {
		return false
	}
	prevDot := false
	for _, r := range slug {
		switch r {
		case '/', '\\', 0:
			return false
		case '.':
			if prevDot {
				return false // ".." traversal
			}
			prevDot = true
		default:
			prevDot = false
		}
	}
	return true
}

// at returns s[i] or "" when out of range (defends against misaligned arrays).
func at(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return ""
}
