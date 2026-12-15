// 与 Go 侧 httpapi/wire.go 的 JSON 结构一一对应（snake_case）。字段只声明
// 前端用到的部分，多余字段由 JSON 解析自然忽略。

export type CampaignState =
  "draft" | "committed" | "open" | "closed" | "archived" | "discarded";

export type Phase = "converging" | "ready" | "failed" | "gone" | "queued";

export interface CampaignSummary {
  id: string;
  name: string;
  state: CampaignState;
  disclosure: string;
  mode: "offensive" | "adversarial";
  window_open_at: string;
  window_close_at: string;
  cleanup_state?: "not_applicable" | "pending" | "complete";
}

export interface CampaignList {
  campaigns: CampaignSummary[];
}

export interface CampaignTeam {
  email?: string;
  user_id?: string;
  activated?: boolean;
  id: string;
  name: string;
}

export type ReleaseMode = "auto" | "force_open" | "force_closed";
export interface ReleaseRule {
  mode: ReleaseMode;
  prerequisite_revision_ids: string[];
}
export interface ReleaseDecision {
  closing?: boolean;
  mode: ReleaseMode;
  available: boolean;
  reason: string;
  missing_prerequisite_revision_ids: string[];
}
export interface CampaignScenario {
  release?: ReleaseRule;
  ordinal?: number;
  revision_id: string;
  display_name: string;
}

export interface CampaignDetail {
  scoring_policy?: {
    mode: "fixed" | "locked_exponential";
    minimum_percent: number;
    half_life_teams: number;
  };
  version: number;
  retired_scenarios: (CampaignScenario & {
    cleanup_state: "pending" | "complete";
  })[];
  id: string;
  name: string;
  state: CampaignState;
  disclosure: string;
  mode: "offensive" | "adversarial";
  reset_max: number;
  reset_cooldown_seconds: number;
  window_open_at: string;
  window_close_at: string;
  teams: CampaignTeam[];
  scenarios: CampaignScenario[];
}

export interface AssignmentSummary {
  match_id?: string;
  red_team_id?: string;
  red_team_name?: string;
  release?: ReleaseDecision;
  ordinal?: number;
  display_name?: string;
  retired?: boolean;
  admin_paused?: boolean;
  admin_archived?: boolean;
  suspend_pending?: boolean;
  cleanup_state?: string;
  control_version?: number;
  seat_role?: "red" | "blue";
  generation?: number;
  topology_name?: string;
  assignment_id: string;
  team_id: string;
  scenario_revision_id: string;
  ready_deadline_at: string;
  phase: Phase;
  outcome: string | null;
  failure_class: string | null;
  failure_message: string | null;
  active: boolean;
}

export interface AssignmentList {
  campaign_id: string;
  ready_count: number;
  failed_count: number;
  assignments: AssignmentSummary[];
}
export type RuntimeDiagnosis =
  | "not_started"
  | "in_progress"
  | "waiting_for_worker"
  | "awaiting_cleanup"
  | "retrying_cleanup"
  | "needs_recovery"
  | "settled";
// GET /v1/assignments/{id}/runtime: newest generation first.
export interface AssignmentRuntime {
  assignment_id: string;
  generation: number;
  reset?: {
    id: string;
    status: string;
    old_generation: number;
    new_generation?: number;
    failure?: string;
    created_at: string;
    updated_at: string;
  };
  generations: {
    generation: number;
    topology: string;
    worker: string | null;
    placed_at?: string;
    diagnosis: RuntimeDiagnosis;
    operation: {
      intent: string;
      status: string;
      run_id?: string;
      error_code?: string;
      attempts: number;
      retries: number;
    } | null;
  }[];
}
export interface AssignmentDetail {
  retired?: boolean;
  admin_paused?: boolean;
  admin_archived?: boolean;
  suspend_pending?: boolean;
  cleanup_state?: string;
  control_version?: number;
  topology?: {
    name: string;
    nodes: { name: string; address: string; state: string }[];
  } | null;
  assignment_id: string;
  campaign_id: string;
  team_id: string;
  scenario_revision_id: string;
  ready_deadline_at: string;
  phase: Phase;
  outcome: string | null;
  failure_class: string | null;
  failure_message: string | null;
  conditions: {
    type: string;
    status: string;
    reason: string;
    message: string;
    failed_checks: string[];
  }[];
  events: {
    occurred_at: string;
    actor: string;
    from_phase: string;
    to_phase: string;
    reason: string;
    message: string;
  }[];
}

export interface ScenarioSummary {
  revision_id: string;
  substrate?: "docker" | "firecracker" | "libvirt" | "mixed";
  published_at?: string;
  name: string;
  difficulty: string;
}

export interface ScenarioList {
  scenarios: ScenarioSummary[];
}

export interface PublishScenarioResult {
  revision_id: string;
  digest: string;
}

export interface RemoveScenariosResult {
  removed: string[];
}

export interface ScenarioFlag {
  name: string;
  node: string;
  value: number;
}

export interface ScenarioDetail {
  revision_id: string;
  name: string;
  difficulty: string;
  description: string;
  task_low: string;
  task_mid: string;
  task_high: string;
  flags: ScenarioFlag[];
}

export interface BuildScenario {
  release?: ReleaseRule;
  revision_id: string;
  display_name: string;
}

export interface BuildCampaignRequest {
  reset_max?: number;
  reset_cooldown_seconds?: number;
  campaign_id?: string;
  name: string;
  disclosure: string;
  mode: "offensive" | "adversarial";
  max_teams: number;
  scenarios: BuildScenario[];
  window_open_at: string;
  window_close_at: string;
}

export interface BuildCampaignResult {
  scoring_sync_error?: string;
  campaign_id: string;
}

export interface ScoreboardMember {
  name: string;
  score: number;
}

export interface ScoreboardEntry {
  team_id: string;
  team_name: string;
  reached_at?: string;
  pos: number;
  name: string;
  campaign_id: string;
  score: number;
  members: ScoreboardMember[];
}

export interface ScoreboardList {
  standings: ScoreboardEntry[];
}

export interface ScorePoint {
  t: number;
  score: number;
}

export interface ScoreSeries {
  team_id: string;
  team_name: string;
  name: string;
  campaign_id: string;
  points: ScorePoint[];
}

export interface ScoreboardHistory {
  series: ScoreSeries[];
}

export interface SlaSegment {
  up: boolean;
  duration_seconds: number;
}

export interface SlaService {
  average_response_ms?: number | null;
  service: string;
  node: string;
  uptime: number;
  segments: SlaSegment[];
  checks?: SlaCheck[];
}

export interface SlaCheck {
  response_ms?: number | null;
  timestamp: number;
  status: "up" | "down" | "unknown";
}

export interface SlaEnvironment {
  topology: string;
  team_id: string;
  services: SlaService[];
}

export interface SlaResult {
  campaign_id: string;
  window_seconds: number;
  environments: SlaEnvironment[];
}

export interface ContestantMe {
  campaign_id: string;
  team_id: string;
  name: string;
  assignments: AssignmentSummary[];
}

export interface ContestantScore {
  name: string;
  pos: number;
  score: number;
}

export interface ApiCredential {
  id: string;
  name: string;
  expires_at: string;
  revoked_at?: string;
  principal?: {
    kind?: string;
    scopes?: string[];
    bounds?: {
      campaign_id?: string;
      team_id?: string;
      assignment_id?: string;
      generation?: number;
    };
  };
}

export interface PortalPackageResult {
  bundle_zip_base64?: string;
  credential?: ApiCredential;
}

export interface ContestantPackage {
  assignment_id: string;
  team_id: string;
  scenario_revision_id: string;
  wireguard_config: string;
  task: string;
  agents_md?: string;
  wireguard_skill_md?: string;
  flag_skill_md?: string;
  bundle_zip_base64?: string;
}

export interface AddTeamResult {
  invitation?: string;
  campaign_id: string;
  team_id: string;
  name: string;
  team_token?: string;
  expires_at?: string;
}

export interface TeamEntry {
  campaign_id: string;
  team_id: string;
  name: string;
}

export interface TeamList {
  teams: TeamEntry[];
}

export interface ImportTeamsRequest {
  csv: string;
}

export interface PreviewTeamsResult {
  rows: { email: string; name: string }[];
}

export interface ImportTeamsResult {
  invitations?: Record<string, string>;
  campaign_id: string;
  imported: number;
  total: number;
  failures?: string[];
  team_tokens?: Record<string, string>;
}

export interface AccessCodeResult {
  configured?: boolean;
  needs_reset?: boolean;
  access_code: string;
}

export interface MatchEnvironment {
  retired?: boolean;
  assignment_id: string;
  scenario_revision_id: string;
  ordinal: number;
}
export interface MatchSummary {
  id: string;
  campaign_id: string;
  red_team_id: string;
  blue_team_id?: string;
  max_active_environments: number;
  environments: MatchEnvironment[];
}
export interface MatchList {
  matches: MatchSummary[];
}

export interface FlagProgress {
  items: {
    number: number;
    solved: boolean;
    score: number;
    solved_at?: string;
  }[];
  solved: number;
  score: number;
}

export interface SubmissionHistory {
  items: {
    id: string;
    submitted_at: string;
    generation?: number;
    checkpoint?: number;
    status: "correct" | "incorrect" | "already_solved";
    score_delta: number;
  }[];
  next_cursor?: string;
  complete_since: string;
}

export interface ScoreboardSnapshot {
  campaign_id: string;
  snapshot_at: string;
  standings: ScoreboardEntry[];
  series: ScoreSeries[];
}
