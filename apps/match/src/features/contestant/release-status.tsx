import type { AssignmentSummary, ContestantMe } from "../../types";
import { Blank } from "../../components/page";
export function releaseMessage(a: AssignmentSummary) {
  if (!a.release) return "正在读取赛题发布状态，请刷新";
  if (a.release.available) return "已开放";
  return a.release.reason === "force_closed"
    ? "管理员已统一关闭此赛题"
    : a.release.reason === "prerequisites_unsolved"
      ? "等待完成全部前置赛题"
      : "赛题当前不可访问";
}
export function LockedChallenge({
  assignment,
  me,
}: {
  assignment: AssignmentSummary;
  me: ContestantMe;
}) {
  const missing = assignment.release?.missing_prerequisite_revision_ids ?? [];
  return (
    <Blank
      title={releaseMessage(assignment)}
      description={
        missing.length
          ? `需要先完成：${missing.map((id) => me.assignments.find((a) => a.scenario_revision_id === id)?.display_name ?? id).join("、")}。所有计分点完成后自动解锁，不会自动切换环境。`
          : "请等待管理员开放。已获得的成绩不会被清除。"
      }
    />
  );
}
