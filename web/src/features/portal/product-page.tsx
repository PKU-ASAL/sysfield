import { Link } from "react-router-dom";
import { GitHubLogoIcon } from "@radix-ui/react-icons";
import { Globe, Trophy, Boxes, Network, ShieldCheck, Star } from "lucide-react";
import { Button } from "../../components/ui/button";
import { CatalogCard } from "./catalog-card";
import { Badge } from "../../components/ui/badge";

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
          aria-label={`查看 ${name} 的 GitHub 仓库并加星（新窗口）`}
        />
      }
    >
      <GitHubLogoIcon data-icon="inline-start" aria-hidden="true" />
      GitHub
      <Star data-icon="inline-end" aria-hidden="true" />
    </Button>
  );
}

export function ProductPage() {
  return (
    <div className="portal-products">
      <header className="products-intro">
        <h1 tabIndex={-1}>面向 Agent 训练与评测的交互环境基础设施</h1>
        <p>
          连接异构拓扑、任务编排与攻防观测，为强化学习、长程决策与对抗博弈研究提供可交互的环境和可追溯的反馈。
        </p>
      </header>
      <div className="products-collection-head">
        <h2>团队项目</h2>
        <span>PKU-ASAL</span>
      </div>
      <section className="products-grid repository-grid" aria-label="团队工具">
        {products.map(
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
                  {repository ? "公开仓库" : "待开源"}
                </Badge>
              }
              heading={
                <>
                  <div className="repository-owner">PKU-ASAL /</div>
                  <h2>{name}</h2>
                  <div className="catalog-card-subtitle">{subtitle}</div>
                </>
              }
              description={description}
              actions={
                <>
                  {repository ? (
                    <RepositoryStar name={name} url={repository} />
                  ) : (
                    <Button
                      nativeButton={false}
                      role="link"
                      variant="outline"
                      size="sm"
                      render={<Link to="/auth/continue?choose=1" />}
                    >
                      <Trophy data-icon="inline-start" aria-hidden="true" />
                      参加比赛
                    </Button>
                  )}
                  {name === "sysarmor" && (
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
                          aria-label="sysarmor 项目主页（新窗口）"
                        />
                      }
                    >
                      <Globe data-icon="inline-start" aria-hidden="true" />
                      项目主页
                    </Button>
                  )}
                </>
              }
            >
              <div className="repository-tags">
                {tags.map((tag) => (
                  <Badge key={tag} variant="secondary">
                    {tag}
                  </Badge>
                ))}
              </div>
            </CatalogCard>
          ),
        )}
      </section>
    </div>
  );
}
