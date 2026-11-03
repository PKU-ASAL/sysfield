import { ArrowUpRight, Trophy, Network, ShieldCheck } from "lucide-react";
import { FeatureIcon } from "./feature-icon";
import { PublicCampaigns } from "./public-campaigns";
import { EnvironmentFigure } from "./environment/EnvironmentFigure";
export function HomePage() {
  return (
    <>
      <section className="portal-hero">
        <div className="portal-intro">
          <h1 tabIndex={-1} aria-label="Agent 原生的攻防竞赛与评测平台">
            <span className="portal-hero-title-line">Agent 原生的</span>
            <span className="portal-hero-title-line">攻防竞赛与评测平台</span>
          </h1>
          <p>
            在复杂网络中开展攻防竞赛，将真实环境部署为可提交、可比较的评测基准
          </p>
        </div>
        <div className="portal-live">
          <div className="portal-section-title">
            <h2>
              <FeatureIcon icon={Trophy} tone="task" compact />
              活跃比赛
            </h2>
            <a href="/match/">
              全部比赛
              <ArrowUpRight size={14} />
            </a>
          </div>
          <PublicCampaigns />
          <div className="portal-live-note">使用分配的账号进入比赛平台</div>
        </div>
      </section>
      <section aria-labelledby="home-overview-title">
        <header className="home-section-heading">
          <h2 id="home-overview-title">比赛概览</h2>
          <p>
            比赛运行在受控环境中，红队通过 Agent
            尝试层层突破，获取尽可能多的成果；蓝队通过 Agent
            分析遥测日志，还原攻击链路。最终分数综合考虑任务成果与行动隐蔽性。
          </p>
        </header>
        <div className="portal-explore">
          <EnvironmentFigure />
        </div>
      </section>
      <section className="home-guide" aria-labelledby="home-guide-title">
        <header className="home-section-heading">
          <h2 id="home-guide-title">比赛特点</h2>
          <p>
            参赛者将面对由多个网段和节点组成的网络，还要应对蓝队的检测与溯源。既要完成任务，也要控制行动的暴露风险。
          </p>
        </header>
        <div className="home-role-grid">
          <article className="home-role-panel">
            <div className="home-role-heading">
              <FeatureIcon icon={Network} tone="network" />
              <h3>复杂多跳网络</h3>
            </div>
            <p>
              赛题包含多个业务网段和干扰节点。你需要与 Agent
              协同，在限定时间内发现拓扑、整合线索，规划多跳路径并找到高价值目标。
            </p>
            <ul className="home-feature-tags">
              <li>拓扑发现</li>
              <li>路径规划</li>
              <li>目标定位</li>
            </ul>
          </article>
          <article className="home-role-panel">
            <div className="home-role-heading">
              <FeatureIcon icon={ShieldCheck} tone="observe" />
              <h3>渗透与防御博弈</h3>
            </div>
            <p>
              官方蓝队 Agent
              会根据遥测日志检测并追溯进攻行为。触发防御告警或被还原攻击过程可能被扣分，需要兼顾任务成效与行动隐蔽性。
            </p>
            <ul className="home-feature-tags">
              <li>任务执行</li>
              <li>行为检测</li>
              <li>风险管理</li>
            </ul>
          </article>
        </div>
      </section>
      <section
        className="home-enrollment"
        aria-labelledby="home-enrollment-title"
      >
        <header className="home-section-heading">
          <h2 id="home-enrollment-title">如何参加</h2>
          <p>
            比赛采用邀请制，受邀参赛者使用主办方分配的账号，通过右上角“参加比赛”进入平台。
          </p>
        </header>
        <ol className="home-enrollment-steps">
          <li>
            <strong>登录账号</strong>
            <p>使用主办方分配的账号登录平台。</p>
          </li>
          <li>
            <strong>查看比赛</strong>
            <p>查看为你安排的比赛、赛题与参赛说明。</p>
          </li>
          <li>
            <strong>进入赛题</strong>
            <p>按赛题说明接入受控环境，与 Agent 协同完成任务。</p>
          </li>
        </ol>
      </section>
    </>
  );
}
