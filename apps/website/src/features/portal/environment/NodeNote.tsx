import { useTranslation } from "../../../i18n/locale";
import { Flag } from "lucide-react";
import type { CSSProperties } from "react";

export type NoteContent = {
  node: string;
  zone: string;
  title: string;
  red: string;
  blue: string;
  flag?: { id: string; taken: boolean; where: string };
};

export function NodeNote({
  note,
  style,
  onClose,
}: {
  note: NoteContent;
  style: CSSProperties;
  onClose: () => void;
}) {
  const { t, text: i18nText } = useTranslation();

  return (
    <div
      className="env-note"
      role="dialog"
      aria-labelledby="env-note-title"
      style={style}
    >
      <button
        type="button"
        className="env-note-close"
        aria-label={t("关闭")}
        onClick={onClose}
      >
        ×
      </button>
      <p className="env-note-zone">{i18nText(note.zone)}</p>
      <h3 id="env-note-title">{i18nText(note.title)}</h3>
      <div className="env-note-sides">
        <section className="env-note-side is-red">
          <h4>{t("红队")}</h4>
          <p>{i18nText(note.red)}</p>
        </section>
        <section className="env-note-side is-blue">
          <h4>{t("蓝队")}</h4>
          <p>{i18nText(note.blue)}</p>
        </section>
      </div>
      {i18nText(
        note.flag ? (
          <p className="env-note-flag">
            <Flag size={10} aria-hidden="true" />
            {t("靶标")} {i18nText(note.flag.id)}{" "}
            {i18nText(note.flag.taken ? "已获取" : "未获取")} {t("· 位于")}
            {i18nText(note.flag.where)}
          </p>
        ) : null,
      )}
    </div>
  );
}
