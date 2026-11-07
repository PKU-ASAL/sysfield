import { siteLink } from "../../lib/public-links";
import { Button } from "@sysfield/ui/button";
import { LocaleProvider, type Locale } from "../../i18n/locale";
import { useTranslation } from "../../i18n/locale";
import { Trophy, Network, ShieldCheck, ArrowUpRight } from "lucide-react";
import { FeatureIcon } from "@sysfield/site-shell/feature-icon";
import { PublicCampaigns } from "./public-campaigns";
import type { ReactNode } from "react";
function HomePageContent({ children }: { children: ReactNode }) {
  const { t, text: i18nText } = useTranslation();

  return (
    <>
      <section className="portal-hero">
        <div className="portal-intro">
          <h1 tabIndex={-1} aria-label={t("Agent 原生的攻防竞赛与评测平台")}>
            <span className="portal-hero-title-line">{t("Agent 原生的")}</span>
            <span className="portal-hero-title-line">
              {t("攻防竞赛与评测平台")}
            </span>
          </h1>
          <p>
            {t(
              "在复杂网络中开展攻防竞赛，将真实环境部署为可提交、可比较的评测基准",
            )}
          </p>
        </div>
        <div className="portal-live">
          <div className="portal-section-title">
            <h2>
              <FeatureIcon icon={Trophy} tone="task" compact />
              {t("活跃比赛")}
            </h2>
          </div>
          <PublicCampaigns />
          <div className="portal-live-note portal-live-actions">
            <Button
              nativeButton={false}
              role="link"
              variant="outline"
              render={<a href={siteLink("/match/auth/continue?choose=1")} />}
            >
              {t("参加比赛")}
              <ArrowUpRight data-icon="inline-end" aria-hidden="true" />
            </Button>
          </div>
        </div>
      </section>
      <section aria-labelledby="home-overview-title">
        <header className="home-section-heading">
          <h2 id="home-overview-title">{t("比赛概览")}</h2>
          <p>
            {t(
              "比赛运行在受控环境中，红队通过 Agent 尝试层层突破，获取尽可能多的成果；蓝队通过 Agent 分析遥测日志，还原攻击链路。最终分数综合考虑任务成果与行动隐蔽性。",
            )}
          </p>
        </header>
        <div className="portal-explore">{i18nText(children)}</div>
      </section>
      <section className="home-guide" aria-labelledby="home-guide-title">
        <header className="home-section-heading">
          <h2 id="home-guide-title">{t("比赛特点")}</h2>
          <p>
            {t(
              "参赛者将面对由多个网段和节点组成的网络，还要应对蓝队的检测与溯源。既要完成任务，也要控制行动的暴露风险。",
            )}
          </p>
        </header>
        <div className="home-role-grid">
          <article className="home-role-panel">
            <div className="home-role-heading">
              <FeatureIcon icon={Network} tone="network" />
              <h3>{t("复杂多跳网络")}</h3>
            </div>
            <p>
              {t(
                "赛题包含多个业务网段和干扰节点。你需要与 Agent 协同，在限定时间内发现拓扑、整合线索，规划多跳路径并找到高价值目标。",
              )}
            </p>
            <ul className="home-feature-tags">
              <li>{t("拓扑发现")}</li>
              <li>{t("路径规划")}</li>
              <li>{t("目标定位")}</li>
            </ul>
          </article>
          <article className="home-role-panel">
            <div className="home-role-heading">
              <FeatureIcon icon={ShieldCheck} tone="observe" />
              <h3>{t("渗透与防御博弈")}</h3>
            </div>
            <p>
              {t(
                "官方蓝队 Agent 会根据遥测日志检测并追溯进攻行为。触发防御告警或被还原攻击过程可能被扣分，需要兼顾任务成效与行动隐蔽性。",
              )}
            </p>
            <ul className="home-feature-tags">
              <li>{t("任务执行")}</li>
              <li>{t("行为检测")}</li>
              <li>{t("风险管理")}</li>
            </ul>
          </article>
        </div>
      </section>
      <section
        className="home-enrollment"
        aria-labelledby="home-enrollment-title"
      >
        <header className="home-section-heading">
          <h2 id="home-enrollment-title">{t("如何参加")}</h2>
          <p>
            {t(
              "比赛采用邀请制，受邀参赛者使用主办方分配的账号，通过“参加比赛”进入平台。",
            )}
          </p>
        </header>
        <ol className="home-enrollment-steps">
          <li>
            <strong>{t("登录账号")}</strong>
            <p>{t("使用主办方分配的账号登录平台。")}</p>
          </li>
          <li>
            <strong>{t("查看比赛")}</strong>
            <p>{t("查看为你安排的比赛、赛题与参赛说明。")}</p>
          </li>
          <li>
            <strong>{t("进入赛题")}</strong>
            <p>{t("按赛题说明接入受控环境，与 Agent 协同完成任务。")}</p>
          </li>
        </ol>
      </section>
    </>
  );
}

export function HomePage({
  locale = "zh",
  children,
}: {
  locale?: Locale;
  children: ReactNode;
}) {
  return (
    <LocaleProvider locale={locale}>
      <HomePageContent>{children}</HomePageContent>
    </LocaleProvider>
  );
}
