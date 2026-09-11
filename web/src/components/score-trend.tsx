import type { ScoreSeries } from "../lib/types";

const PALETTE = ["#3b82f6", "#16a34a", "#dc2626", "#ca8a04", "#8b5cf6", "#0891b2", "#db2777", "#65a30d"];

export function ScoreTrend({ series }: { series: ScoreSeries[] }) {
  const nonEmpty = series.filter((s) => s.points.length > 0);
  if (nonEmpty.length === 0) {
    return (
      <div className="py-8 text-center text-sm text-muted-foreground">
        暂无解题数据，趋势图需至少一次提交。
      </div>
    );
  }

  let minT = Infinity;
  let maxT = -Infinity;
  let maxScore = 0;
  for (const s of nonEmpty) {
    for (const p of s.points) {
      if (p.t < minT) minT = p.t;
      if (p.t > maxT) maxT = p.t;
      if (p.score > maxScore) maxScore = p.score;
    }
  }
  if (minT === maxT) maxT = minT + 3600;
  if (maxScore <= 0) maxScore = 100;

  const W = 900;
  const H = 300;
  const padL = 52;
  const padR = 16;
  const padT = 12;
  const padB = 30;
  const iw = W - padL - padR;
  const ih = H - padT - padB;
  const x = (t: number) => padL + ((t - minT) / (maxT - minT)) * iw;
  const y = (score: number) => padT + ih - (score / maxScore) * ih;

  const yTicks = niceTicks(maxScore, 4);
  const xTicks = timeTicks(minT, maxT, 5);

  return (
    <div>
      <svg viewBox={`0 0 ${W} ${H}`} className="w-full" role="img" aria-label="得分随时间趋势">
        {yTicks.map((tv) => (
          <g key={`y-${tv}`}>
            <line x1={padL} y1={y(tv)} x2={W - padR} y2={y(tv)} stroke="var(--border)" strokeWidth={1} />
            <text x={padL - 8} y={y(tv) + 4} textAnchor="end" fontSize={11} fill="var(--muted-foreground)">
              {tv}
            </text>
          </g>
        ))}
        {xTicks.map((tv) => (
          <text key={`x-${tv}`} x={x(tv)} y={H - padB + 18} textAnchor="middle" fontSize={11} fill="var(--muted-foreground)">
            {fmtTick(tv)}
          </text>
        ))}
        {nonEmpty.map((s, i) => {
          const color = PALETTE[i % PALETTE.length];
          const d = s.points
            .map((p, j) => `${j === 0 ? "M" : "L"}${x(p.t).toFixed(1)},${y(p.score).toFixed(1)}`)
            .join(" ");
          const last = s.points[s.points.length - 1];
          return (
            <g key={s.name}>
              <path d={d} fill="none" stroke={color} strokeWidth={2} strokeLinejoin="round" />
              <circle cx={x(last.t)} cy={y(last.score)} r={3.5} fill={color} />
            </g>
          );
        })}
      </svg>
      <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
        {nonEmpty.map((s, i) => (
          <span key={s.name} className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
            <span className="inline-block h-2.5 w-2.5 rounded-sm" style={{ background: PALETTE[i % PALETTE.length] }} />
            {s.name}
          </span>
        ))}
      </div>
    </div>
  );
}

function niceTicks(max: number, count: number): number[] {
  const raw = max / count;
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const norm = raw / mag;
  let step: number;
  if (norm <= 1) step = 1;
  else if (norm <= 2) step = 2;
  else if (norm <= 5) step = 5;
  else step = 10;
  step *= mag;
  const ticks: number[] = [];
  for (let v = 0; v <= max; v += step) ticks.push(Math.round(v));
  if (ticks[ticks.length - 1] < max) ticks.push(Math.round(max));
  return ticks;
}

function timeTicks(minT: number, maxT: number, count: number): number[] {
  const step = (maxT - minT) / count;
  const ticks: number[] = [];
  for (let i = 0; i <= count; i++) ticks.push(minT + i * step);
  return ticks;
}

function fmtTick(t: number): string {
  return new Date(t * 1000).toLocaleTimeString("zh-CN", {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}
