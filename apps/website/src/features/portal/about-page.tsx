import { LocaleProvider, type Locale } from "../../i18n/locale";
import { useTranslation } from "../../i18n/locale";
import {
  ArrowUpRight,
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
function AboutPageContent() {
  const { t, text: i18nText } = useTranslation();

  return (
    <div className="portal-about-research about-lab-page">
      <header className="about-intro">
        <h1 tabIndex={-1}>{t("关于我们")}</h1>
      </header>
      <section className="lab-identity lab-prose" aria-label={t("实验室介绍")}>
        <p>
          {t(
            "北京大学计算机学院操作系统实验室长期从事泛在计算环境下的操作系统安全研究，围绕系统溯源分析、攻击检测与防护、AI 系统安全等方向，将系统机制与行为证据结合，构建可用于真实系统的安全分析方法。",
          )}
        </p>
        <p>
          {t(
            "实验室的代表工作涵盖系统审计、在线攻击检测与模型隐私保护。团队将相关研究积累应用于 sysField，构建多网段拓扑与检测防御相结合的演练环境，为 Agent 攻防竞赛与能力评测提供支撑。",
          )}
        </p>
        <a
          className="about-source-link"
          href="https://cs.pku.edu.cn/cse/info/1003/1326.htm"
          target="_blank"
          rel="noopener noreferrer"
          aria-label={t("查看详情：北京大学计算机学院研究报道（新窗口）")}
        >
          {t("学院报道")}
          <ArrowUpRight size={14} aria-hidden="true" />
        </a>
      </section>
      <section className="lab-work" aria-labelledby="lab-work-title">
        <header>
          <h2 id="lab-work-title">{t("代表工作")}</h2>
        </header>
        <div className="lab-publications">
          {i18nText(
            [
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
                    <span>{i18nText(work.venue)}</span>
                    <time dateTime={work.year}>{i18nText(work.year)}</time>
                  </div>
                }
                heading={<h3>{i18nText(work.name)}</h3>}
                description={work.text}
                actions={
                  <span className="catalog-card-area">
                    {i18nText(work.area)}
                  </span>
                }
              />
            )),
          )}
        </div>
      </section>
    </div>
  );
}

export function AboutPage({ locale = "zh" }: { locale?: Locale }) {
  return (
    <LocaleProvider locale={locale}>
      <AboutPageContent />
    </LocaleProvider>
  );
}
