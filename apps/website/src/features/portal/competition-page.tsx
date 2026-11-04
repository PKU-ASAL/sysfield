import { ArrowUpRight } from "lucide-react";
import { LocaleProvider, useTranslation, type Locale } from "../../i18n/locale";

const registrationUrl = "https://geekgame.pku.edu.cn";

function CompetitionContent() {
  const { locale } = useTranslation();
  const copy = (zh: string, en: string) => (locale === "en" ? en : zh);
  const awards = [
    [copy("一等奖", "First prize"), "3", "4,000", "1", "5,000"],
    [copy("二等奖", "Second prize"), "5", "2,000", "2", "3,000"],
    [copy("三等奖", "Third prize"), "10", "1,000", "3", "2,000"],
  ];
  return (
    <article className="competition-page">
      <header className="competition-hero">
        <p className="competition-kicker">
          {copy(
            "2026「京华杯」信息安全综合能力竞赛 · 北京大学赛道",
            "2026 Jinghua Cup · Peking University track",
          )}
        </p>
        <div className="competition-wordmark" aria-hidden="true">
          GeekGame <span>2026</span>
        </div>
        <h1>
          {copy(
            "第六届北京大学信息安全综合能力竞赛",
            "The 6th PKU Information Security Competition",
          )}
        </h1>
        <p className="competition-dates">
          {copy("2026 年 11 月 15 日至 28 日", "November 15–28, 2026")}
        </p>
        <div className="competition-hero-actions">
          <a
            className="competition-primary"
            href={registrationUrl}
            target="_blank"
            rel="noopener noreferrer"
          >
            {copy("第一阶段 · 报名参赛", "Stage 1 · Register")}
            <ArrowUpRight size={16} strokeWidth={1.5} aria-hidden="true" />
          </a>
          <a
            className="competition-secondary"
            href="/match/auth/continue?choose=1"
          >
            {copy("第二阶段 · 受邀参赛", "Stage 2 · Invitation entry")}
            <ArrowUpRight size={16} strokeWidth={1.5} aria-hidden="true" />
          </a>
        </div>
      </header>
      <nav
        className="competition-contents"
        aria-label={copy("赛事目录", "Event contents")}
      >
        <a href="#overview">{copy("比赛简介", "Overview")}</a>
        <a href="#stages">{copy("赛程与赛制", "Format")}</a>
        <a href="#awards">{copy("奖项设置", "Awards")}</a>
        <a href="#participation">{copy("参赛方式", "Participate")}</a>
        <a href="#organizers">{copy("相关单位", "Organizers")}</a>
      </nav>
      <section id="overview" className="competition-section">
        <h2>{copy("比赛简介", "About the competition")}</h2>
        <p>
          {copy(
            "“京华杯”信息安全综合能力竞赛由北京大学和清华大学共同举办，旨在为同学们提供接触安全技能与创新技术的机会，促进人才选拔和两校学生的交流。GeekGame 2026 是本届赛事的北京大学校内赛。",
            "The Jinghua Cup is jointly held by Peking University and Tsinghua University, giving students opportunities to explore security skills and new technologies. GeekGame 2026 is its Peking University campus competition.",
          )}
        </p>
        <p>
          {copy(
            "本届比赛分为人机协同 CTF 与人机协同智能渗透两个阶段。从安全解题到网络实战，参赛者可以借助 AI 辅助工具，在解决问题的过程中探索智能体与网络安全的结合。",
            "This edition has two stages: human–AI collaborative CTF and human–AI collaborative penetration testing. Participants can use AI tools to solve security challenges and explore agent-assisted security in practice.",
          )}
        </p>
      </section>
      <section id="stages" className="competition-section">
        <h2>{copy("赛程与赛制", "Schedule and format")}</h2>
        <div className="competition-stage">
          <h3>
            {copy(
              "第一阶段 · 人机协同 CTF",
              "Stage 1 · Human–AI collaborative CTF",
            )}
          </h3>
          <p className="competition-stage-date">
            <time dateTime="2026-11-15T10:00:00+08:00">2026.11.15 10:00</time>
            <span>→</span>
            <time dateTime="2026-11-20T20:00:00+08:00">2026.11.20 20:00</time>
            <small>{copy("北京时间", "UTC+8")}</small>
          </p>
          <p>
            {copy(
              "线上个人赛，采用传统 CTF 赛制，除传统安全领域外，还包含 AI 安全等前沿方向。参赛者不限定使用指定大模型，可通过智能体调用代码生成、漏洞分析、逆向辅助等工具，协同解决安全挑战。",
              "An online individual CTF covering traditional security topics and emerging areas such as AI security. Participants may choose their own models and use agents for code generation, vulnerability analysis and reverse engineering.",
            )}
          </p>
        </div>
        <div className="competition-stage">
          <h3>
            {copy(
              "第二阶段 · 人机协同智能渗透",
              "Stage 2 · Human–AI collaborative penetration testing",
            )}
          </h3>
          <p className="competition-stage-date">
            <time dateTime="2026-11-22T10:00:00+08:00">2026.11.22 10:00</time>
            <span>→</span>
            <time dateTime="2026-11-28T20:00:00+08:00">2026.11.28 20:00</time>
            <small>{copy("北京时间", "UTC+8")}</small>
          </p>
          <p>
            {copy(
              "本阶段采用邀请制，预计邀请第一阶段获奖参赛者，与清华大学校内赛第一阶段的优秀参赛者同台竞技。受邀参赛者通过 sysfield 平台，在指定靶场中与 AI 辅助工具协同完成渗透任务。",
              "This stage is invitation-only, with first-stage awardees expected to compete alongside leading participants from Tsinghua's first stage. Invited participants use sysfield to complete penetration tasks in a designated environment with AI tools.",
            )}
          </p>
        </div>
      </section>
      <section id="awards" className="competition-section">
        <h2>{copy("奖项设置", "Awards")}</h2>
        <div
          className="competition-table-wrap"
          tabIndex={0}
          role="region"
          aria-label={copy("两个阶段的奖项", "Awards for both stages")}
        >
          <table className="competition-awards-table">
            <thead>
              <tr>
                <th rowSpan={2} scope="col">
                  {copy("奖项", "Prize")}
                </th>
                <th colSpan={2} scope="colgroup">
                  {copy("第一阶段", "Stage 1")}
                </th>
                <th colSpan={2} scope="colgroup">
                  {copy("第二阶段", "Stage 2")}
                </th>
              </tr>
              <tr>
                <th scope="col">{copy("名额", "Places")}</th>
                <th scope="col">{copy("奖金 / 人", "CNY / person")}</th>
                <th scope="col">{copy("名额", "Places")}</th>
                <th scope="col">{copy("奖金 / 人", "CNY / person")}</th>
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
        <p>
          {copy(
            "第一阶段另设新生特别奖 3 名，每名 1,000 元，授予本校排名前 50 且在本科新生中排名前三的参赛者。以上奖项均颁发获奖证书。",
            "Stage 1 also offers three freshman awards of CNY 1,000 each, for the top three undergraduate freshmen who place within PKU's top 50. All awardees receive certificates.",
          )}
        </p>
        <p>
          {copy(
            "颁奖仪式拟于 12 月在北京大学举行，具体时间与地点另行通知。",
            "The award ceremony is planned for December at Peking University. The exact date and venue will be announced separately.",
          )}
        </p>
      </section>
      <section id="participation" className="competition-section">
        <h2>{copy("参赛方式", "How to participate")}</h2>
        <p>
          {copy(
            "北京大学在校学生可前往 GeekGame 平台，选择“TPCTF 2026·京华杯·北大校内赛”赛道，使用本人校内学生邮箱（@stu.pku.edu.cn）注册、验证邮箱并报名，参与第一阶段比赛。",
            "PKU students can register at GeekGame, select the “TPCTF 2026 · Jinghua Cup · PKU campus” track, then sign up and verify their @stu.pku.edu.cn student email to join Stage 1.",
          )}
        </p>
        <p>
          {copy(
            "第二阶段通过 sysfield 平台参赛。受邀参赛者使用主办方分配的账号登录，具体接入安排由主办方通知。",
            "Stage 2 runs on sysfield. Invited participants sign in with organizer-issued accounts; access instructions will be provided by the organizers.",
          )}
        </p>
        <a
          className="competition-text-link"
          href={registrationUrl}
          target="_blank"
          rel="noopener noreferrer"
        >
          geekgame.pku.edu.cn
          <ArrowUpRight size={16} strokeWidth={1.5} aria-hidden="true" />
        </a>
      </section>
      <section id="organizers" className="competition-section">
        <h2>{copy("相关单位", "Organizers and supporters")}</h2>
        <dl className="competition-organizers">
          <div>
            <dt>{copy("主办单位", "Host")}</dt>
            <dd>{copy("北京大学计算中心", "PKU Computing Center")}</dd>
          </div>
          <div>
            <dt>{copy("联合主办", "Co-hosts")}</dt>
            <dd>
              {copy("北京大学计算机学院", "PKU School of Computer Science")}
              <br />
              {copy(
                "北京大学信息科学技术学院",
                "PKU School of Electronics Engineering and Computer Science",
              )}
              <br />
              {copy(
                "北京大学长沙计算与数字经济研究院",
                "PKU Changsha Institute for Computing and Digital Economy",
              )}
            </dd>
          </div>
          <div>
            <dt>{copy("承办单位", "Organizing teams")}</dt>
            <dd>
              {copy("北京大学 PKUCC 战队", "PKU PKUCC team")}
              <br />
              {copy("北京大学学生 Linux 俱乐部", "PKU Student Linux Club")}
            </dd>
          </div>
          <div>
            <dt>{copy("特别鸣谢", "Special thanks")}</dt>
            <dd>
              {copy(
                "北京微步在线科技有限公司",
                "Beijing ThreatBook Technology Co., Ltd.",
              )}
              <br />
              {copy("蚂蚁科技集团股份有限公司", "Ant Group")}
            </dd>
          </div>
        </dl>
      </section>
      <section className="competition-section">
        <h2>{copy("联系方式", "Contact")}</h2>
        <p>
          {copy("本届比赛选手 QQ 群：", "Competition QQ group: ")}
          <strong className="competition-contact">1053114117</strong>
          {copy(
            "。赛程、颁奖等后续信息将在群内通知；如有疑问，可在群内联系主办方。",
            ". Schedule and award updates will be posted in the group. Contact the organizers there with any questions.",
          )}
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
