import { useEffect, useRef } from "react";
import { Link } from "react-router-dom";
import {
  ArrowRight,
  ArrowUpRight,
  Trophy,
  Network,
  Fingerprint,
  Flag,
  BookOpen,
  GitPullRequest,
  Layers,
  ShieldCheck,
  FileCheck2,
} from "lucide-react";
import { Button } from "../../components/ui/button";
import { CampaignList } from "./campaigns";

function EnvironmentFigure() {
  const frame = useRef<HTMLIFrameElement>(null);
  useEffect(() => {
    function resize(event: MessageEvent) {
      if (
        event.source !== frame.current?.contentWindow ||
        event.data?.type !== "cyberfield:replay-size"
      )
        return;
      const height = event.data.height;
      if (
        typeof height === "number" &&
        Number.isFinite(height) &&
        height >= 200 &&
        height <= 1600 &&
        frame.current
      ) {
        frame.current.style.height = `${height + 4}px`;
      }
    }
    window.addEventListener("message", resize);
    return () => window.removeEventListener("message", resize);
  }, []);
  return (
    <iframe
      ref={frame}
      className="portal-environment"
      src="/environment-preview.html"
      title="比赛环境演练示意：攻击路径与防御溯源两种视角"
      loading="lazy"
      sandbox="allow-scripts"
    />
  );
}
export function HomePage() {
  return (
    <>
      <section className="portal-hero">
        <div className="portal-intro">
          <h1 tabIndex={-1}>
            在这里参加
            <br />
            安全比赛
          </h1>
          <p>
            接入环境，完成挑战，分析攻防记录。
            <br />
            选手参赛，组织者管理比赛。
          </p>
          <div className="portal-actions">
            <Button
              nativeButton={false}
              role="link"
              size="lg"
              render={<Link to="/competitions" />}
            >
              浏览比赛
              <ArrowRight data-icon="inline-end" />
            </Button>
            <Button
              nativeButton={false}
              role="link"
              variant="ghost"
              size="lg"
              render={<Link to="/product" />}
            >
              了解平台
            </Button>
          </div>
        </div>
        <div className="portal-live">
          <div className="portal-section-title">
            <h2>活跃比赛</h2>
            <Link to="/competitions">
              全部比赛
              <ArrowUpRight size={14} />
            </Link>
          </div>
          <CampaignList activeOnly />
          <div className="portal-live-note">显示当前账号可参加的比赛</div>
        </div>
      </section>
      <section className="portal-explore">
        <div className="portal-explore-head">
          <div>
            <span className="portal-kicker">比赛环境</span>
            <h2>沿 Agent 轨迹取靶标，从遥测还原溯源图</h2>
            <p>
              同一段演练的两种视角：攻击路径以 Agent
              轨迹展开，逐步记录思考、工具调用与结果，并获取沿途靶标；防御溯源从各节点陆续出现的遥测事件出发，连点成图。演练自动播放，点选设备即可对照双方在同一时刻掌握的信息。
            </p>
          </div>
          <Link className="portal-text-link" to="/product">
            了解环境与接入
            <ArrowRight size={14} />
          </Link>
        </div>
        <EnvironmentFigure />
      </section>
      <section className="portal-participation">
        <div>
          <h2>比赛做什么</h2>
          <div className="portal-role">
            <Flag />
            <div>
              <h3>渗透挑战</h3>
              <p>在授权赛题中完成目标，提交当前环境的 Flag。</p>
            </div>
          </div>
          <div className="portal-role">
            <Fingerprint />
            <div>
              <h3>观测与溯源</h3>
              <p>关联进程、网络与时间线，分析并导出观测记录。</p>
            </div>
          </div>
        </div>
        <div>
          <h2>如何参加</h2>
          <ol className="portal-steps">
            <li>
              <strong>登录账号</strong>
              <span>使用已批准的账号进入平台。</span>
            </li>
            <li>
              <strong>输入比赛码</strong>
              <span>向组织者获取比赛码，加入比赛。</span>
            </li>
            <li>
              <strong>进入赛题</strong>
              <span>按分配的角色参赛；固定对局需先完成配对。</span>
            </li>
          </ol>
          <Link className="portal-text-link" to="/auth/continue?choose=1">
            登录并报名
            <ArrowRight size={14} />
          </Link>
        </div>
      </section>
    </>
  );
}
function PageHeading({
  label,
  title,
  children,
}: {
  label: string;
  title: string;
  children: React.ReactNode;
}) {
  return (
    <header className="portal-page-heading">
      <span className="portal-kicker">
        {label.charAt(0) + label.slice(1).toLowerCase()}
      </span>
      <h1 tabIndex={-1}>{title}</h1>
      <p>{children}</p>
    </header>
  );
}
export function CompetitionsPage() {
  return (
    <>
      <PageHeading label="COMPETITIONS" title="比赛">
        查看可以参加的比赛，或继续已加入的比赛。
      </PageHeading>
      <section className="portal-directory">
        <div className="portal-section-title">
          <h2>
            <Trophy size={18} />
            比赛列表
          </h2>
          <Button
            nativeButton={false}
            role="link"
            variant="outline"
            render={<Link to="/auth/continue?choose=1" />}
          >
            使用比赛码报名
          </Button>
        </div>
        <CampaignList />
      </section>
      <div className="portal-inline-help">
        <BookOpen size={17} />
        <p>
          首次报名需要比赛码。已报名的比赛无需再次输入；固定红蓝对局由管理员安排。
        </p>
      </div>
    </>
  );
}
export function ProductPage() {
  return (
    <>
      <PageHeading label="PRODUCT" title="CyberField 能做什么">
        把比赛、环境、接入和观测放在一个工作区中管理。
      </PageHeading>
      <div className="portal-product-figure">
        <EnvironmentFigure />
      </div>
      <div className="portal-document-grid">
        {[
          {
            icon: Layers,
            title: "比赛与环境",
            text: "按比赛组织赛题与对局。比赛开放后，选手按策略激活环境；暂停和重置由平台统一处理。",
          },
          {
            icon: Network,
            title: "受控接入",
            text: "红方获得当前环境的接入权限，环境切换与重置会使旧接入失效。",
          },
          {
            icon: Fingerprint,
            title: "观测归档",
            text: "蓝方与授权观察者读取指定环境的记录，按快照导出证据。观测范围与当前权限保持一致。",
          },
          {
            icon: Flag,
            title: "目标计分",
            text: "提交当前环境的 Flag。每个目标只计分一次，重置不会重复奖励，也不会清除已获得的分数。",
          },
        ].map(({ icon: Icon, title, text }) => (
          <article key={title}>
            <Icon />
            <h2>{title}</h2>
            <p>{text}</p>
          </article>
        ))}
      </div>
    </>
  );
}
export function EvaluationPage() {
  return (
    <>
      <PageHeading label="EVALUATION" title="评测与计分">
        这里说明平台目前如何记录完成情况，以及哪些结果可以用于分析。
      </PageHeading>
      <div className="portal-document-list">
        <article>
          <Flag />
          <div>
            <h2>按目标记录成绩</h2>
            <p>
              红方提交当前环境的
              Flag，平台校验后记录目标完成与得分。同一目标跨重置代次只奖励一次。
            </p>
          </div>
        </article>
        <article>
          <FileCheck2 />
          <div>
            <h2>用记录支持分析</h2>
            <p>
              授权观察者可以读取、关联并导出环境观测。记录用于人工分析，平台不把观测数量直接转换为防御评分。
            </p>
          </div>
        </article>
        <article>
          <ShieldCheck />
          <div>
            <h2>明确结果边界</h2>
            <p>
              当前不提供自动防御评分、Writeup
              评分或公开跨比赛基准榜单。具体比赛成绩在对应比赛工作区中查看。
            </p>
          </div>
        </article>
      </div>
      <Button
        nativeButton={false}
        role="link"
        render={<Link to="/competitions" />}
      >
        前往比赛
        <ArrowRight data-icon="inline-end" />
      </Button>
    </>
  );
}
export function ContributePage() {
  return (
    <>
      <PageHeading label="CONTRIBUTE" title="参与贡献">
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
    <>
      <PageHeading label="ABOUT" title="关于 CyberField">
        一个面向安全竞赛与观测分析的平台。
      </PageHeading>
      <div className="portal-about">
        <p>
          CyberField
          将赛题环境、比赛身份、接入权限和目标计分连接起来。组织者安排比赛与对局，选手在授权范围内完成挑战，观察者通过记录理解过程。
        </p>
        <h2>比赛中的角色</h2>
        <dl>
          <div>
            <dt>组织者</dt>
            <dd>发布赛题、安排对局、审批请求并管理比赛生命周期。</dd>
          </div>
          <div>
            <dt>红方</dt>
            <dd>获得环境接入，完成目标并提交 Flag。</dd>
          </div>
          <div>
            <dt>蓝方 / 观察者</dt>
            <dd>读取和导出授权观测，进行只读分析。</dd>
          </div>
        </dl>
        <h2>关于这个站点</h2>
        <p>
          比赛安排、账号资格与接入问题，请联系本次比赛的组织者。首页环境图用于说明平台概念，不展示真实环境或实时数据。
        </p>
        <Link className="portal-text-link" to="/competitions">
          查看比赛
          <ArrowRight size={14} />
        </Link>
      </div>
    </>
  );
}
