import { useState } from "react";
import { useTranslation } from "react-i18next";
import { reportGame, type GameReportReason } from "../api";

// Reason labels are i18n keys, resolved with t() at render (REASONS itself is module-level,
// so it cannot call the hook directly).
const REASONS: { value: GameReportReason; key: string }[] = [
  { value: "bug", key: "gameReportReasonBug" },
  { value: "rules", key: "gameReportReasonRules" },
  { value: "unclear", key: "gameReportReasonUnclear" },
  { value: "other", key: "reportReasonOther" },
];

// A small flag button (for the game bar) that opens a "report a problem" modal
// for the current game, mirroring the animals' ReportBox. `game` is the backend
// slug (the-mind, just-one, crawler, …).
export function GameReportButton({ game, className }: { game: string; className?: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState<GameReportReason>("bug");
  const [note, setNote] = useState("");
  const [state, setState] = useState<"idle" | "sending" | "done" | "error">("idle");
  const [error, setError] = useState("");

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setState("sending");
    try {
      await reportGame(game, reason, note.trim());
      setState("done");
    } catch (err) {
      setError(err instanceof Error ? err.message : "something went wrong");
      setState("error");
    }
  };

  const close = () => {
    setOpen(false);
    // reset for next time, after the modal is gone
    setTimeout(() => { setState("idle"); setNote(""); setReason("bug"); setError(""); }, 200);
  };

  return (
    <>
      <button
        className={className ?? "report-flag"}
        onClick={() => setOpen(true)}
        title={t("gameReportFlag")}
        aria-label={t("gameReportFlag")}
      >
        ⚑
      </button>

      {open && (
        <div className="modal-overlay" onClick={close}>
          <div className="modal report-modal" onClick={(e) => e.stopPropagation()}>
            <button className="modal-close" onClick={close} aria-label={t("modalClose")}>
              ✕
            </button>

            {state === "done" ? (
              <div className="feedback-done">
                <h2 className="report-title">⚑ {t("reportThanks")}</h2>
                <p>{t("reportSent")}</p>
                <button className="danger-btn" onClick={close}>
                  {t("reportClose")}
                </button>
              </div>
            ) : (
              <form onSubmit={submit}>
                <h2 className="report-title">⚑ {t("gameReportTitle")}</h2>
                <p className="muted-note">
                  {t("gameReportIntro")}
                </p>
                <label className="field">
                  <span>{t("reportWhat")}</span>
                  <select value={reason} onChange={(e) => setReason(e.target.value as GameReportReason)}>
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
                    rows={3}
                    placeholder={t("gameReportDetailsPh")}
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
