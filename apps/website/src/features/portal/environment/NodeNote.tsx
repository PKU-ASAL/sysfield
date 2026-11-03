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
        aria-label="关闭"
        onClick={onClose}
      >
        ×
      </button>
      <p className="env-note-zone">{note.zone}</p>
      <h3 id="env-note-title">{note.title}</h3>
      <div className="env-note-sides">
        <section className="env-note-side is-red">
          <h4>红队</h4>
          <p>{note.red}</p>
        </section>
        <section className="env-note-side is-blue">
          <h4>蓝队</h4>
          <p>{note.blue}</p>
        </section>
      </div>
      {note.flag ? (
        <p className="env-note-flag">
          <Flag size={10} aria-hidden="true" />
          靶标 {note.flag.id} {note.flag.taken ? "已获取" : "未获取"} · 位于
          {note.flag.where}
        </p>
      ) : null}
    </div>
  );
}
