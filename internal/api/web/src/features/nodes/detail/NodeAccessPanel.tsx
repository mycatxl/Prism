import { RefreshCw } from "lucide-react";
import { useEffect, useState } from "react";
import { ControlButton, WorkspaceCard } from "../../../components/control-plane";
import { ErrorState, LoadingState } from "../../../components/ui/QueryState";
import { useI18n } from "../../../i18n";
import { checkServiceName } from "../../intel/checkPresentation";
import type { IntelNodeDetail } from "./api";

export function NodeAccessPanel({
  intel,
  errorMessage,
  isLoading,
  isFetching,
  onRetry,
}: {
  intel: IntelNodeDetail | undefined;
  errorMessage: string;
  isLoading: boolean;
  isFetching: boolean;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  const [nowNs, setNowNs] = useState(() => Date.now() * 1_000_000);
  useEffect(() => {
    const timer = window.setInterval(() => setNowNs(Date.now() * 1_000_000), 15_000);
    return () => window.clearInterval(timer);
  }, []);
  const checks = (intel?.checks ?? [])
    .filter((check) => check.outcome === "available" && Number.isFinite(check.valid_until_ns) && check.valid_until_ns > nowNs)
    .sort((left, right) => left.check_id.localeCompare(right.check_id));

  return (
    <WorkspaceCard
      title={t("可达服务")}
      actions={
        <ControlButton
          variant="ghost"
          size="icon"
          aria-label={t("刷新")}
          isDisabled={isFetching}
          onPress={onRetry}
        >
          <RefreshCw size={15} aria-hidden className={isFetching ? "animate-spin" : undefined} />
        </ControlButton>
      }
    >
      {errorMessage && !intel ? (
        <ErrorState message={errorMessage} />
      ) : isLoading && !intel ? (
        <LoadingState label={t("正在加载服务结果...")} />
      ) : checks.length ? (
        <ul className="grid gap-2 sm:grid-cols-2">
          {checks.map((check) => (
            <li
              key={check.check_id}
              className="flex min-w-0 items-center gap-2.5 rounded-md border border-rule-faint px-3 py-2 text-sm text-ink"
            >
              <span aria-hidden className="workspace-status-dot workspace-status-dot--signal" />
              <span className="truncate">{checkServiceName(check.check_id)}</span>
            </li>
          ))}
        </ul>
      ) : !errorMessage ? (
        <p className="py-2 text-sm text-ink-faint">{t("暂无当前可达结果")}</p>
      ) : null}
      {errorMessage && intel ? <p role="alert" className="workspace-form-error">{errorMessage}</p> : null}
    </WorkspaceCard>
  );
}
