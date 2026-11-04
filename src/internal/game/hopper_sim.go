package game

import "math"

// step advances one tick of every active player's crossing. Obstacles are the
// pure function of (level, time) in hopper_levels.go, so there is no obstacle
// state to advance here: we only move frogs and test the cell each one is on.
func (g *hopperGame) step() {
	t := float64(g.tick) / hopTickHz
	for _, p := range g.players {
		if p.finished || p.dead {
			continue
		}
		if !p.alive {
			if g.tick >= p.respawnAt {
				g.spawn(p)
			}
			continue
		}
		if len(p.inQ) > 0 { // consume one queued hop per tick
			in := p.inQ[0]
			p.inQ = p.inQ[1:]
			g.hop(p, in)
		}
		if g.tick >= p.levelEndAt {
			g.loseLife(p)
			continue
		}
		g.resolveTick(p, t) // evaluate the cell the frog now occupies
	}
	g.checkOver()
}

// hop moves the frog one cell and scores forward progress. dy = +1 is forward
// (toward the home row at the top). The resulting cell is judged by resolveTick.
func (g *hopperGame) hop(p *hopPlayer, in hopInput) {
	lv := hopLevels[p.level]
	p.row = clampInt(p.row+in.dy, 0, len(lv.Lanes)-1)
	p.fx = clampF(p.fx+float64(in.dx), 0, float64(lv.W-1))
	if p.row > p.bestRow { // forward-progress points
		p.score += (p.row - p.bestRow) * hopFwdPoints
		p.bestRow = p.row
	}
}

// resolveTick evaluates the cell the frog currently occupies: ride or drown on
// water, get hit on a road, score or die on the home row.
func (g *hopperGame) resolveTick(p *hopPlayer, t float64) {
	lv := hopLevels[p.level]
	lane := lv.Lanes[p.row]
	center := p.fx + 0.5
	switch lane.Kind {
	case hopHome:
		// snap to the nearest open home slot within tolerance (coming off a
		// drifting log, fx is fractional, so an exact column match is too harsh).
		best, bestD := -1, 0.6
		for i, hc := range lv.HomeCols {
			if d := math.Abs(p.fx - float64(hc)); !p.homes[i] && d <= bestD {
				best, bestD = i, d
			}
		}
		if best >= 0 {
			p.fx = float64(lv.HomeCols[best]) // snap onto the slot
			p.homes[best] = true
			p.homesDone++
			p.score += hopHomePoints
			if p.homesDone == len(lv.HomeCols) {
				p.score += hopLevelBonus
				if p.levelEndAt > g.tick {
					p.score += int((p.levelEndAt-g.tick)/hopTickHz) * 2 // time bonus
				}
				g.advance(p)
			} else {
				g.spawn(p) // next frog, home progress kept
			}
			return
		}
		g.loseLife(p) // landed on the hedge, not an open slot
	case hopWater:
		if lane.obstacleAt(t, center) {
			p.fx += float64(lane.Dir) * lane.Speed / hopTickHz // ride the log
			if p.fx < 0 || p.fx > float64(lv.W-1) {
				g.loseLife(p) // carried off the edge
			}
		} else {
			g.loseLife(p) // drowned
		}
	case hopRoad:
		if lane.obstacleAt(t, center) {
			g.loseLife(p) // hit by traffic
		}
	}
}

// advance moves the player to the next level, or finishes the run.
func (g *hopperGame) advance(p *hopPlayer) {
	if p.level+1 >= len(hopLevels) {
		p.finished = true
		p.alive = false
		p.wins++
		return
	}
	g.enterLevel(p, p.level+1)
}

func (g *hopperGame) loseLife(p *hopPlayer) {
	p.lives--
	p.alive = false
	p.inQ = nil
	if p.lives <= 0 {
		p.dead = true
		return
	}
	p.respawnAt = g.tick + hopRespawnTicks
}

func (g *hopperGame) checkOver() {
	if g.phase != hopPlay || len(g.players) == 0 {
		return
	}
	for _, p := range g.players {
		if !p.finished && !p.dead {
			return
		}
	}
	g.phase = hopOver
	g.winner = g.leader()
}

// leader is the highest score, ties broken by the lowest seat.
func (g *hopperGame) leader() int {
	best, bestScore := -1, -1
	for s := 0; s < hopMaxPlayers; s++ {
		p := g.players[s]
		if p == nil {
			continue
		}
		if p.score > bestScore {
			best, bestScore = s, p.score
		}
	}
	return best
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
