import { LocaleProvider, type Locale } from "../../i18n/locale";
import { useTranslation } from "../../i18n/locale";
import { GitHubLogoIcon } from "@radix-ui/react-icons";
import { Globe, Trophy, Boxes, Network, ShieldCheck, Star } from "lucide-react";
import { Button } from "@sysfield/ui/button";
import { CatalogCard } from "./catalog-card";
import { Badge } from "@sysfield/ui/badge";

const products = [
  {
    name: "sysbox",
    icon: Network,
    subtitle: "声明式实验拓扑管理",
    description:
      "用 HCL 定义计算节点与网络，统一管理 Docker、Firecracker、libvirt 和 Linux 网络实验环境。",
    tags: ["HCL", "多节点拓扑", "环境生命周期"],
    repository: "https://github.com/PKU-ASAL/sysbox",
  },
  {
    name: "sysfield",
    icon: Boxes,
    subtitle: "攻防比赛编排与运行",
    description:
      "连接比赛、对局与赛题环境，统一处理接入、目标计分、重置和观测授权。",
    tags: ["比赛编排", "目标计分", "观测授权"],
    repository: null,
  },
  {
    name: "sysarmor",
    icon: ShieldCheck,
    subtitle: "端点安全与关联分析",
    description:
      "面向 Linux 的采集与检测系统，结合集中策略、实体图关联与事件调查，支持端云协同分析。",
    tags: ["Linux", "端点检测", "证据关联"],
    repository: "https://github.com/PKU-ASAL/sysarmor",
  },
];

// GitHub-style repository link, not an authenticated star action or fabricated counter.
function RepositoryStar({ name, url }: { name: string; url: string }) {
  const { t } = useTranslation();

  return (
    <Button
      nativeButton={false}
      role="link"
      variant="outline"
      size="sm"
      render={
        <a
          href={url}
          target="_blank"
          rel="noopener noreferrer"
          aria-label={t(`查看 ${name} 的 GitHub 仓库并加星（新窗口）`)}
        />
      }
    >
      <GitHubLogoIcon data-icon="inline-start" aria-hidden="true" />
      GitHub
      <Star data-icon="inline-end" aria-hidden="true" />
    </Button>
  );
}

function ProjectPageContent() {
  const { t, text: i18nText } = useTranslation();

  return (
    <div className="portal-products">
      <header className="products-intro">
        <h1 tabIndex={-1}>{t("Agent 训练与评测的交互环境基础设施")}</h1>
        <p>
          {t(
            "连接异构拓扑、任务编排与攻防观测，为强化学习、长程决策与对抗博弈研究提供可交互的环境和可追溯的反馈。",
          )}
        </p>
      </header>
      <div className="products-collection-head">
        <h2>{t("团队项目")}</h2>
        <span>PKU-ASAL</span>
      </div>
      <section
        className="products-grid repository-grid"
        aria-label={t("团队工具")}
      >
        {i18nText(
          products.map(
            ({ name, icon: Icon, subtitle, description, tags, repository }) => (
              <CatalogCard
                key={name}
                icon={Icon}
                tone={
                  name === "sysbox"
                    ? "network"
                    : name === "sysarmor"
                      ? "observe"
                      : "task"
                }
                meta={
                  <Badge variant="outline">
                    {i18nText(repository ? "公开仓库" : "待开源")}
                  </Badge>
                }
                heading={
                  <>
                    <div className="repository-owner">PKU-ASAL /</div>
                    <h2>{i18nText(name)}</h2>
                    <div className="catalog-card-subtitle">
                      {i18nText(subtitle)}
                    </div>
                  </>
                }
                description={description}
                actions={
                  <>
                    {i18nText(
                      repository ? (
                        <RepositoryStar name={name} url={repository} />
                      ) : (
                        <Button
                          nativeButton={false}
                          role="link"
                          variant="outline"
                          size="sm"
                          render={<a href="/" />}
                        >
                          <Trophy data-icon="inline-start" aria-hidden="true" />
                          {t("比赛介绍")}
                        </Button>
                      ),
                    )}
                    {i18nText(
                      name === "sysarmor" && (
                        <Button
                          nativeButton={false}
                          role="link"
                          variant="outline"
                          size="sm"
                          render={
                            <a
                              href="https://sysarmor.pku.edu.cn"
                              target="_blank"
                              rel="noopener noreferrer"
                              aria-label={t("sysarmor 项目主页（新窗口）")}
                            />
                          }
                        >
                          <Globe data-icon="inline-start" aria-hidden="true" />
                          {t("项目主页")}
                        </Button>
                      ),
                    )}
                  </>
                }
              >
                <div className="repository-tags">
                  {i18nText(
                    tags.map((tag) => (
                      <Badge key={tag} variant="secondary">
                        {i18nText(tag)}
                      </Badge>
                    )),
                  )}
                </div>
              </CatalogCard>
            ),
          ),
        )}
      </section>
    </div>
  );
}

export function ProjectPage({ locale = "zh" }: { locale?: Locale }) {
  return (
    <LocaleProvider locale={locale}>
      <ProjectPageContent />
    </LocaleProvider>
  );
}
