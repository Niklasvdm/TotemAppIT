import { useState } from "react";
import { useTranslation } from "react-i18next";
import { reportAnimal, type ReportReason } from "../api";

// Reason labels are i18n keys, resolved with t() at render (REASONS itself is module-level,
// so it cannot call the hook directly).
const REASONS: { value: ReportReason; key: string }[] = [
  { value: "incorrect", key: "reportReasonIncorrect" },
  { value: "unknown", key: "reportReasonUnknown" },
  { value: "poor_description", key: "reportReasonPoor" },
  { value: "other", key: "reportReasonOther" },
];

// A prominent red flag in the top-right corner of the animal page. Many of these
// are very Flemish-specific animals, so readers can flag the odd ones.
export default function ReportBox({ slug }: { slug: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState<ReportReason>("unknown");
  const [note, setNote] = useState("");
  const [state, setState] = useState<"idle" | "sending" | "done" | "error">("idle");
  const [error, setError] = useState("");

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setState("sending");
    try {
      await reportAnimal(slug, reason, note.trim());
      setState("done");
    } catch (err) {
      setError(err instanceof Error ? err.message : "something went wrong");
      setState("error");
    }
  };

  return (
    <>
      <button
        className="report-flag"
        onClick={() => setOpen(true)}
        title={t("reportAnimalFlag")}
        aria-label={t("reportAnimalFlag")}
      >
        ⚑
      </button>

      {open && (
        <div className="modal-overlay" onClick={() => setOpen(false)}>
          <div className="modal report-modal" onClick={(e) => e.stopPropagation()}>
            <button className="modal-close" onClick={() => setOpen(false)} aria-label={t("modalClose")}>
              ✕
            </button>

            {state === "done" ? (
              <div className="feedback-done">
                <h2 className="report-title">⚑ {t("reportThanks")}</h2>
                <p>{t("reportSent")}</p>
                <button className="danger-btn" onClick={() => setOpen(false)}>
                  {t("reportClose")}
                </button>
              </div>
            ) : (
              <form onSubmit={submit}>
                <h2 className="report-title">⚑ {t("reportAnimalTitle")}</h2>
                <p className="muted-note">
                  {t("reportAnimalIntro")}
                </p>
                <label className="field">
                  <span>{t("reportWhat")}</span>
                  <select value={reason} onChange={(e) => setReason(e.target.value as ReportReason)}>
                    {REASONS.map((r) => (
                      <option key={r.value} value={r.value}>
                        {t(r.key)}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>{t("reportDetails")}</span>
                  <textarea
                    value={note}
                    maxLength={280}
                    rows={2}
                    placeholder={t("reportAnimalDetailsPh")}
                    onChange={(e) => setNote(e.target.value)}
                  />
                </label>
                {state === "error" && <p className="form-error">⚠ {error}</p>}
                <button className="danger-btn" type="submit" disabled={state === "sending"}>
                  {state === "sending" ? t("reportSending") : t("reportSend")}
                </button>
              </form>
            )}
          </div>
        </div>
      )}
    </>
  );
}
