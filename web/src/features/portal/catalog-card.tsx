import type { ReactNode } from "react";
import type { LucideIcon } from "lucide-react";
import { Card, CardHeader, CardContent } from "../../components/ui/card";
import { FeatureIcon, type FeatureTone } from "./feature-icon";

/** Shared identity, content and inset actions for projects and publications. */
export function CatalogCard({
  icon,
  tone,
  heading,
  meta,
  description,
  children,
  actions,
  className = "",
}: {
  icon: LucideIcon;
  tone: FeatureTone;
  heading: ReactNode;
  meta?: ReactNode;
  description: string;
  children?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <Card className={`catalog-card ${className}`}>
      <CardHeader>
        <div className="catalog-card-identity">
          <FeatureIcon icon={icon} tone={tone} />
          {meta && <div className="catalog-card-meta">{meta}</div>}
        </div>
        {heading}
      </CardHeader>
      <CardContent>
        <p>{description}</p>
        {children}
      </CardContent>
      {actions && <div className="catalog-card-actions">{actions}</div>}
    </Card>
  );
}
