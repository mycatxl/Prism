import { useQuery } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useWatch, type UseFormReturn } from "react-hook-form";
import {
  ControlButton,
  ControlCheckbox,
  ControlSelect,
  Disclosure,
  QueryBadge,
} from "../../components/control-plane";
import { useI18n } from "../../i18n";
import { purityBandLabel } from "../nodes/quality/presentation";
import { nodeName } from "../nodes/detail/nodeMeta";
import { listIntelChecks } from "../intel/checks";
import { listPlatformNodeFacets, previewPlatformScope } from "./api";
import {
  defaultPlatformFormValues,
  listValues,
  toPlatformPreviewInput,
  toQualityPolicy,
  type PlatformFormValues,
} from "./formModel";
import type { PlatformNodeFacets, PlatformQualityPolicy, PlatformScopePreviewInput } from "./types";

const ipTypeOptions = [
  "residential",
  "mobile",
  "business",
  "wireless",
  "datacenter",
  "non_residential",
  "unknown",
  "conflicting",
] as const;

const purityBandOptions = ["excellent", "clean", "fair", "mixed", "poor", "unknown", "review"] as const;

const protocolLabels: Record<string, string> = {
  shadowsocks: "Shadowsocks",
  vmess: "VMess",
  vless: "VLESS",
  trojan: "Trojan",
  hysteria: "Hysteria",
  hysteria2: "Hysteria 2",
  tuic: "TUIC",
  wireguard: "WireGuard",
  shadowtls: "ShadowTLS",
  socks: "SOCKS",
  http: "HTTP",
  ssh: "SSH",
  anytls: "AnyTLS",
  direct: "Direct",
};

const ipTypeLabels: Record<string, string> = {
  residential: "住宅",
  mobile: "移动",
  business: "企业",
  wireless: "无线",
  datacenter: "机房",
  non_residential: "非住宅",
  unknown: "未知",
  conflicting: "冲突",
};

const exclusionLabels: Record<string, string> = {
  NODE_DISABLED: "订阅被禁用",
  NODE_UNHEALTHY: "无可用出口或已熔断",
  TAG_FILTER: "旧标签规则",
  EGRESS_UNKNOWN: "未获取到出口 IP",
  REGION_FILTER: "地区",
  SUBSCRIPTION_FILTER: "订阅",
  PROTOCOL_FILTER: "协议",
  IP_TYPE_FILTER: "网络类型",
  PURITY_BAND_FILTER: "纯净度",
  LATENCY_UNKNOWN: "没有延迟记录",
  QUALITY_REJECTED: "质量策略",
};

const qualityReasonPrefix = "QUALITY_";

type CriterionOption = {
  value: string;
  label: string;
  hint?: string;
};

function mergeOptions(options: CriterionOption[], selected: string[]): CriterionOption[] {
  const known = new Set(options.map((option) => option.value));
  const extra = [...new Set(selected)]
    .filter((value) => !known.has(value))
    .map((value) => ({ value, label: value, hint: "已不在当前清单中" }));
  return [...options, ...extra];
}

function CheckboxList({
  name,
  options,
  selected,
  onChange,
  excluding = false,
}: {
  idPrefix: string;
  name: string;
  options: CriterionOption[];
  selected: string[];
  onChange: (next: string[]) => void;
  excluding?: boolean;
}) {
  const { t } = useI18n();
  const toggle = (value: string) => {
    onChange(selected.includes(value) ? selected.filter((item) => item !== value) : [...selected, value]);
  };

  return (
    <div role="group" aria-label={name} className="workspace-criteria-options">
      {options.length === 0 ? (
        <p className="workspace-muted">{t("当前节点池里没有可选值")}</p>
      ) : (
        <div className="workspace-criteria-options__items">
          {options.map((option) => {
            const checked = selected.includes(option.value);
            return (
              <ControlCheckbox
                key={option.value}
                isSelected={checked}
                onChange={() => toggle(option.value)}
                label={option.label}
                hint={option.hint ? t(option.hint) : undefined}
                className={checked ? "is-selected" : undefined}
              />
            );
          })}
        </div>
      )}
      <p className="workspace-criteria-options__summary">
        {excluding
          ? selected.length === 0 ? t("不排除任何地区") : t("已排除 {{count}} 个地区", { count: selected.length })
          : selected.length === 0
          ? t("不限（任何值都通过）")
          : t("已选 {{count}} 项；命中任意一项即通过本项", { count: selected.length })}
      </p>
    </div>
  );
}

function CriterionField({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <div className="workspace-criteria-field">
      <div className="workspace-criteria-field__title">{label}</div>
      {children}
      {hint ? <p className="workspace-criteria-field__hint">{hint}</p> : null}
    </div>
  );
}

function ScopePreview({ criteriaKey, request }: { criteriaKey: string; request: PlatformScopePreviewInput }) {
  const { t } = useI18n();
  const [debouncedKey, setDebouncedKey] = useState(criteriaKey);

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedKey(criteriaKey), 500);
    return () => window.clearTimeout(timer);
  }, [criteriaKey]);

  const preview = useQuery({
    queryKey: ["platform-scope-preview", debouncedKey],
    queryFn: () => previewPlatformScope(request),
    enabled: debouncedKey === criteriaKey,
    staleTime: 5_000,
  });

  const result = debouncedKey === criteriaKey ? preview.data : undefined;
  const headline = result
    ? result.truncated
      ? t("匹配 ≥ {{count}} 个节点", { count: result.matched })
      : t("匹配 {{count}} 个节点", { count: result.matched })
    : t("正在计算匹配节点…");
  const exclusions = result
    ? Object.entries(result.excluded_by)
        .sort((a, b) => b[1] - a[1])
        .slice(0, 3)
    : [];

  return (
    <div className="workspace-scope-preview" aria-live="polite" role="region" aria-label={t("平台加载的节点")} tabIndex={0}>
      {preview.isError ? (
        <p className="workspace-form-error">{t("预览失败：无法连接后端，保存时仍会校验。")}</p>
      ) : (
        <>
          <div className="workspace-scope-preview__head">
            <strong>{headline}</strong>
            {preview.isFetching && debouncedKey === criteriaKey ? <span>{t("刷新中…")}</span> : null}
            {result?.truncated ? (
              <QueryBadge tone="warn" label={t("扫描结果为下限")} />
            ) : null}
          </div>

          {result && result.sample.length > 0 ? (
            <div className="workspace-scope-preview__sample">
              {result.sample.map((node) => (
                <QueryBadge
                  key={node.node_hash}
                  label={`${nodeName(node)}${node.region ? ` · ${node.region.toUpperCase()}` : ""}${node.protocol ? ` · ${protocolLabels[node.protocol] ?? node.protocol}` : ""}`}
                />
              ))}
              {result.matched > result.sample.length ? (
                <span>{t("另有 {{count}} 个未显示", { count: result.matched - result.sample.length })}</span>
              ) : null}
            </div>
          ) : null}

          {result && result.matched === 0 ? (
            <p className="workspace-form-warning">{t("当前条件没有匹配到任何节点；请减少条件或放宽取值。")}</p>
          ) : null}

          {exclusions.length > 0 ? (
            <p className="workspace-scope-preview__exclusions">
              {t("被排除的原因（首个命中的条件）：")}{" "}
              {exclusions
                .map(([reason, count]) => {
                  const label = reason.startsWith(qualityReasonPrefix)
                    ? exclusionLabels.QUALITY_REJECTED
                    : exclusionLabels[reason] ?? reason;
                  return `${t(label)} ${count}`;
                })
                .join(" · ")}
            </p>
          ) : null}
        </>
      )}
    </div>
  );
}

type NodeCriteriaFieldsProps = {
  form: UseFormReturn<PlatformFormValues>;
  idPrefix: string;
  currentPolicy?: PlatformQualityPolicy;
  onQualityPolicyChange?: (policy: PlatformQualityPolicy | undefined) => void;
};

export function NodeCriteriaFields({ form, idPrefix, currentPolicy, onQualityPolicyChange }: NodeCriteriaFieldsProps) {
  const { t } = useI18n();
  const [unlockExpanded, setUnlockExpanded] = useState<boolean | null>(null);
  const facetsQuery = useQuery({
    queryKey: ["platform-node-facets"],
    queryFn: listPlatformNodeFacets,
    staleTime: 30_000,
    refetchInterval: 60_000,
  });
  const watched = useWatch({ control: form.control });
  const values: PlatformFormValues = useMemo(
    () => ({ ...defaultPlatformFormValues, ...watched }) as PlatformFormValues,
    [watched],
  );
  const previewRequest = useMemo(() => toPlatformPreviewInput(values, currentPolicy), [values, currentPolicy]);
  const criteriaKey = useMemo(() => JSON.stringify(previewRequest), [previewRequest]);
  const facets: PlatformNodeFacets | undefined = facetsQuery.data;
  const regionValues = [...new Set(listValues(values.region_filters_text).map((value) => value.toLowerCase()))];
  const positiveRegions = regionValues.filter((value) => !value.startsWith("!"));
  const excludedRegions = regionValues.filter((value) => value.startsWith("!")).map((value) => value.slice(1));

  const regionOptions = mergeOptions(
    (facets?.regions ?? []).map((code) => ({ value: code.toLowerCase(), label: code.toUpperCase() })),
    [...positiveRegions, ...excludedRegions],
  ).map((option) => ({ ...option, label: option.value.toUpperCase() }));
  const protocolOptions = mergeOptions(
    (facets?.protocols ?? []).map((protocol) => ({
      value: protocol,
      label: protocolLabels[protocol] ?? protocol,
    })),
    values.protocols,
  );
  const subscriptionOptions = mergeOptions(
    (facets?.subscriptions ?? []).map((sub) => ({
      value: sub.id,
      label: sub.name || sub.id,
      hint: t("{{count}} 个节点", { count: sub.node_count }),
    })),
    values.subscription_filters,
  );

  return (
    <div className="workspace-criteria">
      <div className="workspace-criteria__intro">
        <div className="workspace-criteria__title">
          <span>{t("平台加载的节点")}</span>
          <QueryBadge tone="signal" label={t("条件同时生效（AND）")} />
        </div>
        {facets ? (
          <span>
            {facets.truncated
              ? t("选项来自节点池（已扫描 {{scanned}} / {{total}} 个节点）", {
                  scanned: facets.scanned,
                  total: facets.total_nodes,
                })
              : t("选项来自当前节点池（共 {{total}} 个节点）", { total: facets.total_nodes })}
          </span>
        ) : facetsQuery.isError ? (
          <span className="workspace-form-error">{t("节点池选项暂时不可用，仍可保存已有条件。")}</span>
        ) : null}
      </div>

      <div className="workspace-criteria__grid">
        <CriterionField label={t("国家 / 地区")} hint={t("取自节点的出口地区（GeoIP 或探测结果）。")}>
          <CheckboxList
            idPrefix={idPrefix}
            name="region"
            options={regionOptions}
            selected={positiveRegions}
            onChange={(next) => {
              const excluded = regionValues.filter((value) => value.startsWith("!"));
              form.setValue("region_filters_text", [...next, ...excluded].join("\n"), { shouldDirty: true });
            }}
          />
        </CriterionField>

        <CriterionField label={t("排除地区")} hint={t("命中任一排除地区的节点都不会进入平台；排除优先于允许地区。")}>
          <CheckboxList
            idPrefix={idPrefix}
            name={t("排除地区")}
            options={regionOptions}
            selected={excludedRegions}
            excluding
            onChange={(next) => form.setValue("region_filters_text", [...positiveRegions, ...next.map((value) => "!" + value)].join("\n"), { shouldDirty: true })}
          />
        </CriterionField>

        <CriterionField label={t("网络类型（ip_type）")} hint={t("取值来自质量评估模型。")}>
          <CheckboxList
            idPrefix={idPrefix}
            name="ip_type"
            options={ipTypeOptions.map((value) => ({
              value,
              label: `${t(ipTypeLabels[value] ?? value)} (${value})`,
            }))}
            selected={values.ip_types}
            onChange={(next) => form.setValue("ip_types", next, { shouldDirty: true })}
          />
        </CriterionField>

        <CriterionField label={t("纯净度等级")} hint={t("未评估的节点不会通过纯净度条件。")}>
          <CheckboxList
            idPrefix={idPrefix}
            name="purity_band"
            options={purityBandOptions.map((value) => ({
              value,
              label: `${t(purityBandLabel(value))} (${value})`,
            }))}
            selected={values.purity_bands}
            onChange={(next) => form.setValue("purity_bands", next, { shouldDirty: true })}
          />
        </CriterionField>

        <CriterionField label={t("协议")} hint={t("取自节点池里实际存在的协议。")}>
          <CheckboxList
            idPrefix={idPrefix}
            name="protocol"
            options={protocolOptions}
            selected={values.protocols}
            onChange={(next) => form.setValue("protocols", next, { shouldDirty: true })}
          />
        </CriterionField>

        <CriterionField label={t("订阅")} hint={t("节点必须仍被所选订阅引用。")}>
          <CheckboxList
            idPrefix={idPrefix}
            name="subscription"
            options={subscriptionOptions}
            selected={values.subscription_filters}
            onChange={(next) => form.setValue("subscription_filters", next, { shouldDirty: true })}
          />
        </CriterionField>
      </div>

      <Disclosure
        title={t("服务可达要求")}
        open={unlockExpanded ?? Boolean(values.required_checks_text?.trim())}
        onOpenChange={setUnlockExpanded}
      >
        {facetsQuery.isLoading ? <p className="workspace-muted">{t("节点池选项正在读取。服务要求会在候选项就绪后显示。")}</p> : null}
        {facetsQuery.isError || !facets ? <p className="workspace-form-error">{t("节点池选项暂时不可用，请重试后继续编辑服务要求。")}</p> : (
          <UnlockRequirementsField form={form} onEdit={() => setUnlockExpanded(true)} onChange={onQualityPolicyChange} currentPolicy={currentPolicy} />
        )}
      </Disclosure>
      <ScopePreview criteriaKey={criteriaKey} request={previewRequest} />
    </div>
  );
}

function UnlockRequirementsField({
  form,
  onEdit,
  onChange,
  currentPolicy,
}: {
  form: UseFormReturn<PlatformFormValues>;
  onEdit: () => void;
  onChange?: (policy: PlatformQualityPolicy | undefined) => void;
  currentPolicy?: PlatformQualityPolicy;
}) {
  const { t } = useI18n();
  const container = useRef<HTMLDivElement>(null);
  const checksQuery = useQuery({
    queryKey: ["intel", "checks"],
    queryFn: ({ signal }) => listIntelChecks(signal),
    staleTime: 60_000,
  });
  const text = useWatch({ control: form.control, name: "required_checks_text" }) ?? "";
  const entries = useMemo(() => {
    const out: { checkID: string }[] = [];
    for (const line of listValues(text)) {
      const separator = line.indexOf(":");
      const checkID = (separator < 0 ? line : line.slice(0, separator)).trim();
      if (checkID) {
        out.push({ checkID });
      }
    }
    return out;
  }, [text]);
  const checks = checksQuery.data ?? [];
  const chosen = new Set(entries.map((entry) => entry.checkID));

  const write = (next: { checkID: string }[]) => {
    onEdit();
    const required_checks_text = next.map((entry) => `${entry.checkID}:available`).join("\n");
    form.setValue("required_checks_text", required_checks_text, { shouldDirty: true });
    const policy = toQualityPolicy({ ...defaultPlatformFormValues, ...form.getValues(), required_checks_text }, currentPolicy);
    onChange?.(policy);
    return policy;
  };

  return (
    <div ref={container} className="workspace-unlock-requirements">
      {entries.length > 0 ? (
        <ul className="workspace-unlock-requirements__list">
          {entries.map((entry) => {
            const rule = checks.find((check) => check.id === entry.checkID);
            const label = rule?.name || entry.checkID;
            return (
              <li key={entry.checkID} className="workspace-unlock-requirement">
                <span title={entry.checkID}>{label}</span>
                <ControlButton
                  type="button"
                  variant="ghost"
                  size="sm"
                  isIconOnly
                  aria-label={t("移除服务 {{service}}", { service: label })}
                  onPress={() => {
                    write(entries.filter((item) => item.checkID !== entry.checkID));
                    requestAnimationFrame(() => container.current?.querySelector<HTMLElement>('[role="combobox"]')?.focus());
                  }}
                >
                  <X size={14} aria-hidden />
                </ControlButton>
              </li>
            );
          })}
        </ul>
      ) : null}
      <ControlSelect
        aria-label={t("添加服务可达要求")}
        selectedKey=""
        items={[
          { id: "", label: t("添加服务可达要求…") },
          ...checks
            .filter((check) => !chosen.has(check.id))
            .map((check) => ({
              id: check.id,
              label: check.name || check.id,
            })),
        ]}
        onSelectionChange={(key) => {
          if (key && !chosen.has(key)) {
            write([...entries, { checkID: key }]);
          }
        }}
      />
      {checksQuery.isError ? <p className="workspace-form-error">{t("检测项读取失败，稍后可重试。")}</p> : null}
    </div>
  );
}
