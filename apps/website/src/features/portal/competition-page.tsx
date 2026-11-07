import { siteLink } from "../../lib/public-links";
import { ArrowUpRight } from "lucide-react";
import { LocaleProvider, useTranslation, type Locale } from "../../i18n/locale";

import { geekgame2026 as event } from "../../data/competitions/geekgame-2026";

function CompetitionContent() {
  const { t } = useTranslation();
  const awards = [
    [t("一等奖"), "3", "4,000", "1", "5,000"],
    [t("二等奖"), "5", "2,000", "2", "3,000"],
    [t("三等奖"), "10", "1,000", "3", "2,000"],
  ];
  return (
    <article className="competition-page">
      <header className="competition-hero">
        <p className="competition-kicker">{t(event.track)}</p>
        <div className="competition-wordmark" aria-hidden="true">
          GeekGame <span>2026</span>
        </div>
        <h1>{t(event.title, "geekgame2026.title")}</h1>
        <p className="competition-dates">{t(event.dateRange)}</p>
        <div className="competition-hero-actions">
          <a
            className="competition-primary"
            href={event.registrationUrl}
            target="_blank"
            rel="noopener noreferrer"
          >
            {t("第一阶段 · 报名参赛")}
            <ArrowUpRight size={16} strokeWidth={1.5} aria-hidden="true" />
          </a>
          <a
            className="competition-secondary"
            href={siteLink("/match/auth/continue?choose=1")}
          >
            {t("第二阶段 · 受邀参赛")}
            <ArrowUpRight size={16} strokeWidth={1.5} aria-hidden="true" />
          </a>
        </div>
      </header>
      <nav className="competition-contents" aria-label={t("赛事目录")}>
        <a href="#overview">{t("比赛简介")}</a>
        <a href="#stages">{t("赛程与赛制")}</a>
        <a href="#awards">{t("奖项设置")}</a>
        <a href="#participation">
          {t("参赛方式", "geekgame2026.participationLink")}
        </a>
        <a href="#organizers">{t("相关单位")}</a>
      </nav>
      <section id="overview" className="competition-section">
        <h2>{t("比赛简介", "geekgame2026.overviewTitle")}</h2>
        <p>{t(event.introduction)}</p>
        <p>{t(event.formatIntroduction)}</p>
      </section>
      <section id="stages" className="competition-section">
        <h2>{t("赛程与赛制", "geekgame2026.scheduleTitle")}</h2>
        <div className="competition-stage">
          <h3>{t(event.stageOneTitle, "geekgame2026.stageOneTitle")}</h3>
          <p className="competition-stage-date">
            <time dateTime="2026-11-15T10:00:00+08:00">2026.11.15 10:00</time>
            <span>→</span>
            <time dateTime="2026-11-20T20:00:00+08:00">2026.11.20 20:00</time>
            <small>{t("北京时间")}</small>
          </p>
          <p>{t(event.stageOneDescription)}</p>
        </div>
        <div className="competition-stage">
          <h3>{t(event.stageTwoTitle, "geekgame2026.stageTwoTitle")}</h3>
          <p className="competition-stage-date">
            <time dateTime="2026-11-22T10:00:00+08:00">2026.11.22 10:00</time>
            <span>→</span>
            <time dateTime="2026-11-28T20:00:00+08:00">2026.11.28 20:00</time>
            <small>{t("北京时间")}</small>
          </p>
          <p>{t(event.stageTwoDescription)}</p>
        </div>
      </section>
      <section id="awards" className="competition-section">
        <h2>{t("奖项设置")}</h2>
        <div
          className="competition-table-wrap"
          tabIndex={0}
          role="region"
          aria-label={t("两个阶段的奖项")}
        >
          <table className="competition-awards-table">
            <thead>
              <tr>
                <th rowSpan={2} scope="col">
                  {t("奖项")}
                </th>
                <th colSpan={2} scope="colgroup">
                  {t("第一阶段")}
                </th>
                <th colSpan={2} scope="colgroup">
                  {t("第二阶段")}
                </th>
              </tr>
              <tr>
                <th scope="col">{t("名额")}</th>
                <th scope="col">{t("奖金 / 人")}</th>
                <th scope="col">{t("名额")}</th>
                <th scope="col">{t("奖金 / 人")}</th>
              </tr>
            </thead>
            <tbody>
              {awards.map(([name, n1, money1, n2, money2]) => (
                <tr key={name}>
                  <th scope="row">{name}</th>
                  <td>{n1}</td>
                  <td>¥{money1}</td>
                  <td>{n2}</td>
                  <td>¥{money2}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <p>{t(event.freshmanAwards)}</p>
        <p>{t(event.ceremony)}</p>
      </section>
      <section id="participation" className="competition-section">
        <h2>{t("参赛方式")}</h2>
        <p>{t(event.registration)}</p>
        <p>{t(event.invitedEntry)}</p>
        <a
          className="competition-text-link"
          href={event.registrationUrl}
          target="_blank"
          rel="noopener noreferrer"
        >
          geekgame.pku.edu.cn
          <ArrowUpRight size={16} strokeWidth={1.5} aria-hidden="true" />
        </a>
      </section>
      <section id="organizers" className="competition-section">
        <h2>{t("相关单位", "geekgame2026.organizersTitle")}</h2>
        <dl className="competition-organizers">
          <div>
            <dt>{t("主办单位")}</dt>
            <dd>{t("北京大学计算中心")}</dd>
          </div>
          <div>
            <dt>{t("联合主办")}</dt>
            <dd>
              {t("北京大学计算机学院")}
              <br />
              {t("北京大学信息科学技术学院")}
              <br />
              {t("北京大学长沙计算与数字经济研究院")}
            </dd>
          </div>
          <div>
            <dt>{t("承办单位")}</dt>
            <dd>
              {t("北京大学 PKUCC 战队")}
              <br />
              {t("北京大学学生 Linux 俱乐部")}
            </dd>
          </div>
          <div>
            <dt>{t("特别鸣谢")}</dt>
            <dd>
              {t("北京微步在线科技有限公司")}
              <br />
              {t("蚂蚁科技集团股份有限公司")}
            </dd>
          </div>
        </dl>
      </section>
      <section className="competition-section">
        <h2>{t("联系方式")}</h2>
        <p>
          {t("本届比赛选手 QQ 群：")}
          <strong className="competition-contact">{event.contactGroup}</strong>
          {t(event.contactNote)}
        </p>
      </section>
    </article>
  );
}
export function CompetitionPage({ locale = "zh" }: { locale?: Locale }) {
  return (
    <LocaleProvider locale={locale}>
      <CompetitionContent />
    </LocaleProvider>
  );
}
