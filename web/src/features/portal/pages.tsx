import { Link } from "react-router-dom";
import {
  ArrowUpRight,
  Trophy,
  Network,
  BookOpen,
  GitPullRequest,
  ShieldCheck,
  Fingerprint,
  LockKeyhole,
  ScrollText,
  Cpu,
  Timer,
  Globe,
  Search,
  BrainCircuit,
} from "lucide-react";
import { CatalogCard } from "./catalog-card";
import { FeatureIcon } from "./feature-icon";
import { CampaignList } from "./campaigns";
import { EnvironmentFigure } from "./environment/EnvironmentFigure";

export { ProductPage } from "./product-page";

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
            <Link to="/competitions">
              全部比赛
              <ArrowUpRight size={14} />
            </Link>
          </div>
          <CampaignList activeOnly />
          <div className="portal-live-note">显示当前账号可参加的比赛</div>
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
function PageHeading({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <header className="portal-page-heading">
      <h1 tabIndex={-1}>{title}</h1>
      <p>{children}</p>
    </header>
  );
}
export function CompetitionsPage() {
  return (
    <>
      <PageHeading title="比赛">
        查看可以参加的比赛，或继续已加入的比赛。
      </PageHeading>
      <section className="portal-directory">
        <div className="portal-section-title">
          <h2>
            <FeatureIcon icon={Trophy} tone="task" compact />
            比赛列表
          </h2>
        </div>
        <CampaignList />
      </section>
    </>
  );
}
export { EvaluationPage } from "./evaluation-page";

export function ContributePage() {
  return (
    <>
      <PageHeading title="参与贡献">
        可以从一个问题、一份文档或一组测试开始。
      </PageHeading>
      <div className="portal-document-list">
        <article>
          <GitPullRequest />
          <div>
            <h2>反馈问题</h2>
            <p>
              联系部署方或比赛组织者，提供页面、发生时间、预期结果与实际结果。截图和日志请先移除账号凭据及其他敏感内容。
            </p>
          </div>
        </article>
        <article>
          <BookOpen />
          <div>
            <h2>改进使用说明</h2>
            <p>
              补充报名、接入、重置与观测导出的说明，帮助参赛者更快找到需要的信息。
            </p>
          </div>
        </article>
        <article>
          <GitPullRequest />
          <div>
            <h2>提交代码与测试</h2>
            <p>
              通过项目维护方提供的代码仓库提交变更，描述问题、最终行为与验证结果。场景贡献请先与维护方确认发布规范。
            </p>
          </div>
        </article>
      </div>
      <p className="portal-footnote">
        代码仓库与联系方式由部署方提供；本页不代收提交内容。
      </p>
    </>
  );
}
export function AboutPage() {
  return (
    <div className="portal-about-research about-lab-page">
      <header className="about-intro">
        <h1 tabIndex={-1}>关于我们</h1>
      </header>
      <section className="lab-identity lab-prose" aria-label="实验室介绍">
        <p>
          北京大学计算机学院操作系统实验室长期从事泛在计算环境下的操作系统安全研究，围绕系统溯源分析、攻击检测与防护、AI
          系统安全等方向，将系统机制与行为证据结合，构建可用于真实系统的安全分析方法。
        </p>
        <p>
          实验室的代表工作涵盖系统审计、在线攻击检测与模型隐私保护。团队将相关研究积累应用于
          sysField，构建多网段拓扑与检测防御相结合的演练环境，为 Agent
          攻防竞赛与能力评测提供支撑。
        </p>
        <a
          className="about-source-link"
          href="https://cs.pku.edu.cn/cse/info/1003/1326.htm"
          target="_blank"
          rel="noopener noreferrer"
          aria-label="查看详情：北京大学计算机学院研究报道（新窗口）"
        >
          学院报道
          <ArrowUpRight size={14} aria-hidden="true" />
        </a>
      </section>
      <section className="lab-work" aria-labelledby="lab-work-title">
        <header>
          <h2 id="lab-work-title">代表工作</h2>
        </header>
        <div className="lab-publications">
          {[
            {
              name: "KnowHow",
              venue: "NDSS",
              year: "2026",
              area: "行为理解",
              icon: BrainCircuit,
              tone: "observe" as const,
              text: "基于攻击生命周期建模，实时理解与推理 APT 攻击行为。",
            },
            {
              name: "DPUaudit",
              venue: "HPCA",
              year: "2025",
              area: "系统审计",
              icon: Cpu,
              tone: "network" as const,
              text: "利用 DPU 与拉取式架构，降低系统审计的主机开销。",
            },
            {
              name: "RT-NoDrop",
              venue: "RTSS",
              year: "2025",
              area: "实时系统",
              icon: Timer,
              tone: "task" as const,
              text: "面向实时系统，提供可预测且安全的系统审计方案。",
            },
            {
              name: "ProvAudit",
              venue: "IEEE TDSC",
              year: "2025",
              area: "隐私分析",
              icon: LockKeyhole,
              tone: "research" as const,
              text: "利用系统溯源数据，增强高级隐私推理能力。",
            },
            {
              name: "Query Provenance Analysis",
              venue: "S&P",
              year: "2025",
              area: "AI 系统安全",
              icon: Search,
              tone: "research" as const,
              text: "针对基于查询的黑盒攻击，研究高效且鲁棒的防御方法。",
            },
            {
              name: "NodLink",
              venue: "NDSS",
              year: "2024",
              area: "检测与溯源",
              icon: Fingerprint,
              tone: "observe" as const,
              text: "在线关联系统溯源证据，实现高效、细粒度的 APT 攻击检测与调查。",
            },
            {
              name: "TEESlice",
              venue: "S&P",
              year: "2024",
              area: "模型隐私",
              icon: LockKeyhole,
              tone: "research" as const,
              text: "研究可信执行环境下的模型划分，兼顾端侧模型隐私与执行效率。",
            },
            {
              name: "NoDrop",
              venue: "USENIX Security",
              year: "2023",
              area: "系统审计",
              icon: ScrollText,
              tone: "task" as const,
              text: "采用多线程架构与 threadlet 资源隔离，实现安全可信的溯源日志采集。",
            },
            {
              name: "ProvWeb",
              venue: "IEEE TDSC",
              year: "2023",
              area: "网站检测",
              icon: Globe,
              tone: "network" as const,
              text: "从系统溯源视角检测恶意网站，实验 F1 Score 达 93.7%–99.7%。",
            },
          ].map((work) => (
            <CatalogCard
              key={work.name}
              className="lab-publication"
              icon={work.icon}
              tone={work.tone}
              meta={
                <div className="lab-publication-meta">
                  <span>{work.venue}</span>
                  <time dateTime={work.year}>{work.year}</time>
                </div>
              }
              heading={<h3>{work.name}</h3>}
              description={work.text}
              actions={<span className="catalog-card-area">{work.area}</span>}
            />
          ))}
        </div>
      </section>
    </div>
  );
}
