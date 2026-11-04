import { useTranslation } from "../../i18n/locale";
import type { ReactNode } from "react";
import type { LucideIcon } from "lucide-react";
import { Card, CardHeader, CardContent } from "@sysfield/ui/card";
import { FeatureIcon, type FeatureTone } from "@sysfield/site-shell/feature-icon";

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
  const { text: i18nText } = useTranslation();

  return (
    <Card className={`catalog-card ${className}`}>
      <CardHeader>
        <div className="catalog-card-identity">
          <FeatureIcon icon={icon} tone={tone} />
          {i18nText(
            meta && <div className="catalog-card-meta">{i18nText(meta)}</div>,
          )}
        </div>
        {i18nText(heading)}
      </CardHeader>
      <CardContent>
        <p>{i18nText(description)}</p>
        {i18nText(children)}
      </CardContent>
      {i18nText(
        actions && (
          <div className="catalog-card-actions">{i18nText(actions)}</div>
        ),
      )}
    </Card>
  );
}
