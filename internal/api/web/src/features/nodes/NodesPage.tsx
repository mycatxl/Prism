import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDownUp, ArrowLeft, ArrowRight, ArrowUpRight, Copy, Download, ExternalLink, Globe2, Network, Radar, Radio, RefreshCw, ShieldCheck, Zap } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { ControlButton, ControlInput, ControlSelect, ControlTabs, DetailFact, Disclosure, EmptyWorkState, FilterChip, InspectorDrawer, ObjectList, ObjectRow, WorkspacePage, StatusMark, WorkspaceCard } from "../../components/control-plane";
import { ToastContainer } from "../../components/control-plane";
import { useToast } from "../../hooks/useToast";
import { useI18n } from "../../i18n";
import { formatApiErrorMessage } from "../../lib/error-message";
import { opsPaths } from "../../lib/paths";
import { formatDateTime } from "../../lib/time";
import { listPlatformNodeFacets, listPlatforms } from "../platforms/api";
import { listNodeSubscriptionOptions } from "./subscriptionOptions";
import { listIntelChecks } from "../intel/checks";
import { createIntelJob } from "../jobs/api";
import type { IntelJobScope } from "../jobs/types";
import { buildBulkIntelScope, hasUnsupportedFilters } from "./intelScope";
import { getAllRegions, getRegionName } from "./regions";
import { nodeAvailableCheckFilters, nodeCheckFilterError, nodeFilterError, nodeHealthFilters, nodeHealthMode, nodeLatencyPreset, removeNodeAvailableCheckFilter, updateNodeFilterParams, updateNodeLatencyPreset } from "./filters";
import { exportNodes, getNode, listNodes, NODE_EXPORT_FORMATS, probeEgress, probeLatency, type NodeExportFormat } from "./api";
import type { NodeListQuery, NodeSummary, NodeSortBy } from "./types";
import { getQualityStatus, inspectNode, qualityPollingInterval } from "./quality/api";
import { QualityDetails } from "./quality/QualityDetails";
import { ExitRecordsPanel } from "./quality/ExitRecordsPanel";
import { nodeConfidenceOptions, nodeFilterValueLabel, nodeIPTypeOptions, nodePurityBandOptions, nodePurityStateOptions, nodeQualityStateOptions, nodeVerdictOptions, nodeProtocolLabel } from "./filterOptions";
import { NodeIntelPanel } from "./NodeIntel";
import { NodePrivacyFacts } from "./detail/NodePrivacyFacts";
import { NodeTransportWarning } from "./detail/NodeTransportWarning";
import { nodeName as nameOf } from "./detail/nodeMeta";

const sizes = [20, 50, 100, 200] as const;

const exportLabels: Record<NodeExportFormat, string> = { singbox: "sing-box JSON", mihomo: "mihomo / Clash YAML", v2rayn: "v2rayN Base64", uri: "URI 分享链接", proxy: "代理地址", csv: "CSV 分析表", json: "JSON 分析数据" };
const sortLabels: Record<NodeSortBy, string> = { tag: "节点名称", created_at: "创建时间", failure_count: "连续失败", region: "地区", purity_score: "纯净度", latency: "参考延迟", assessed_at: "最近检测" };
const healthLabels: Record<string, string> = { all: "全部", healthy: "健康", circuit_open: "降级", error: "危急", disabled: "禁用", custom: "自定义" };
const commonRegions = ["HK", "JP", "SG", "US", "TW", "CN", "GB", "DE"];
const qualityFilterKeys = new Set(["ip_type", "quality_state", "risk_grade", "purity_band", "purity_state", "purity_reason", "purity_min", "purity_max", "verdict", "confidence_min", "native", "asn", "probed_since", "check"]);

type HealthTone = "neutral" | "signal" | "warn" | "alert";

function nodeState(node: NodeSummary): { label: string; tone: HealthTone } {
  if (!node.enabled) return { label: "禁用", tone: "neutral" };
  if (!node.has_outbound) return { label: "危急", tone: "alert" };
  if (node.circuit_open_since) return { label: "降级", tone: "warn" };
  return { label: "健康", tone: "signal" };
}

function integer(value: string | null, fallback: number) {
  const parsed = Number(value);
  return value !== null && Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : fallback;
}

function optionalInteger(value: string): number | undefined {
  if (!value.trim()) return undefined;
  const parsed = Number(value);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : undefined;
}

function toneForState(tone: HealthTone): "neutral" | "signal" | "warn" | "alert" {
  return tone;
}

function DetailSection({ title, children }: { title: ReactNode; children: ReactNode }) {
  return <section className="workspace-node-detail-section"><h3>{title}</h3>{children}</section>;
}

export function NodesPage() {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { toasts, showToast, dismissToast } = useToast();
  const [exportFormat, setExportFormat] = useState<NodeExportFormat>("csv");
  const [editingLatency, setEditingLatency] = useState(false);
  const [qualityExpanded, setQualityExpanded] = useState<boolean | null>(null);
  const view = params.get("view") === "exits" ? "exits" : "nodes";
  const selected = view === "nodes" ? params.get("selected") || "" : "";
  const page = integer(params.get("page"), 0);
  const rawSize = integer(params.get("size"), 50);
  const pageSize = sizes.includes(rawSize as (typeof sizes)[number]) ? rawSize : 50;
  const sort = (Object.keys(sortLabels) as NodeSortBy[]).includes(params.get("sort") as NodeSortBy) ? params.get("sort") as NodeSortBy : "tag";
  const order = params.get("order") === "desc" ? "desc" : "asc";
  const mode = nodeHealthMode(params);
  const keyword = params.get("tag_keyword") || params.get("tag") || "";
  const filter = {
    ip_type: params.get("ip_type") || "",
    quality_state: params.get("quality_state") || "",
    risk_grade: params.get("risk_grade") || "",
    purity_band: params.get("purity_band") || "",
    purity_state: params.get("purity_state") || "",
    purity_reason: params.get("purity_reason") || "",
    protocol: params.get("protocol") || "",
    tag_keyword: keyword,
    platform_id: params.get("platform_id") || "",
    subscription_id: params.get("subscription_id") || "",
    region: params.get("region")?.trim() || "",
    egress_ip: params.get("egress_ip") || "",
    has_egress_ip: params.get("has_egress_ip") || "",
    latency_min: params.get("latency_min")?.trim() || "",
    latency_max: params.get("latency_max")?.trim() || "",
    purity_min: params.get("purity_min") || "",
    purity_max: params.get("purity_max") || "",
    verdict: params.get("verdict") || "",
    confidence_min: params.get("confidence_min") || "",
    native: params.get("native") || "",
    asn: params.get("asn") || "",
    country: params.get("country")?.trim() || "",
    probed_since: params.get("probed_since") || "",
  };
  const selectedChecks = nodeAvailableCheckFilters(params);
  const validationError = nodeFilterError({ ...filter, status: params.get("status") || "", enabled: params.get("enabled") || "", has_outbound: params.get("has_outbound") || "", circuit_open: params.get("circuit_open") || "" }) || nodeCheckFilterError(params);
  const modeFilter = nodeHealthFilters(params);
  const nodeQuery: NodeListQuery = {
    ...filter,
    ...modeFilter,
    limit: pageSize,
    offset: page * pageSize,
    cursor: params.get("cursor") || undefined,
    sort_by: sort,
    sort_order: order,
    latency_min: filter.latency_min ? Number(filter.latency_min) : undefined,
    latency_max: filter.latency_max ? Number(filter.latency_max) : undefined,
    has_egress_ip: filter.has_egress_ip === "true" ? true : filter.has_egress_ip === "false" ? false : undefined,
    purity_min: optionalInteger(filter.purity_min),
    purity_max: optionalInteger(filter.purity_max),
    asn: optionalInteger(filter.asn),
    native: filter.native === "true" ? true : filter.native === "false" ? false : undefined,
    verdict: filter.verdict || undefined,
    confidence_min: filter.confidence_min || undefined,
    country: filter.country || undefined,
    check: selectedChecks,
  };

  const qualityStatus = useQuery({ queryKey: ["quality", "status"], queryFn: getQualityStatus, refetchInterval: (query) => qualityPollingInterval(query.state.data) });
  const nodesQuery = useQuery({ queryKey: ["nodes", nodeQuery], queryFn: ({ signal }) => listNodes(nodeQuery, signal), enabled: view === "nodes" && !validationError, refetchInterval: qualityPollingInterval(qualityStatus.data) });
  const nodesData = validationError ? undefined : nodesQuery.data;
  const nodes = nodesData?.items ?? [];
  const detailQuery = useQuery({ queryKey: ["node", selected], queryFn: () => getNode(selected), enabled: Boolean(selected), refetchInterval: qualityPollingInterval(qualityStatus.data) });
  const detail = detailQuery.data ?? nodes.find((node) => node.node_hash === selected);
  const platforms = useQuery({ queryKey: ["platforms", "node-filter"], queryFn: () => listPlatforms({ limit: 1000 }), enabled: view === "nodes", staleTime: 60_000 });
  const nodeFacets = useQuery({ queryKey: ["platforms", "node-filter-facets"], queryFn: listPlatformNodeFacets, enabled: view === "nodes", staleTime: 15_000 });
  const subscriptions = useQuery({ queryKey: ["subscriptions", "node-filter"], queryFn: ({ signal }) => listNodeSubscriptionOptions(signal), enabled: view === "nodes", staleTime: 60_000 });
  const checksQuery = useQuery({ queryKey: ["intel", "checks"], queryFn: ({ signal }) => listIntelChecks(signal), enabled: view === "nodes", staleTime: 300_000 });
  const checks = checksQuery.data ?? [];
  const update = (key: string, value: string) => setParams((previous) => key.startsWith("check:")
    ? removeNodeAvailableCheckFilter(previous, key.slice("check:".length))
    : updateNodeFilterParams(previous, key, value), { replace: true, state: location.state });
  const changeView = (nextView: string) => setParams((previous) => {
    const next = new URLSearchParams(previous);
    if (nextView === "exits") next.set("view", "exits"); else next.delete("view");
    next.delete("selected");
    return next;
  }, { replace: true, state: location.state });
  const open = (hash: string) => setParams((previous) => { const next = new URLSearchParams(previous); next.set("selected", hash); return next; }, { state: { nodePanel: true } });
  const close = () => { if (location.state?.nodePanel) navigate(-1); else update("selected", ""); };
  const clearFilters = () => {
    setEditingLatency(false);
    setQualityExpanded(null);
    setParams((previous) => {
      const next = new URLSearchParams();
      for (const key of ["view", "selected", "size", "sort", "order"]) { const value = previous.get(key); if (value) next.set(key, value); }
      return next;
    }, { replace: true, state: location.state });
  };

  const goToPage = (nextPage: number, direction: "next" | "previous") => setParams((previous) => {
    const next = new URLSearchParams(previous);
    next.set("page", String(nextPage));
    const cursor = direction === "next" ? nodesData?.next_cursor : nodesData?.previous_cursor;
    if (cursor) next.set("cursor", cursor); else next.delete("cursor");
    return next;
  }, { replace: true, state: location.state });
  const changeSort = (value: string) => setParams((previous) => {
    const next = new URLSearchParams(previous);
    next.set("sort", value);
    next.set("order", value === sort && order === "asc" ? "desc" : "asc");
    next.delete("page");
    next.delete("cursor");
    return next;
  }, { replace: true, state: location.state });

  const probe = useMutation({ mutationFn: ({ hash, kind }: { hash: string; kind: "egress" | "latency" }) => kind === "egress" ? probeEgress(hash) : probeLatency(hash), onSuccess: () => { void queryClient.invalidateQueries({ queryKey: ["nodes"] }); void queryClient.invalidateQueries({ queryKey: ["node"] }); showToast("success", t("探测已完成")); }, onError: (error) => showToast("error", formatApiErrorMessage(error, t)) });
  const qualityProbe = useMutation({ mutationFn: inspectNode, onSuccess: (result) => { void queryClient.invalidateQueries({ queryKey: ["nodes"] }); void queryClient.invalidateQueries({ queryKey: ["node"] }); void queryClient.invalidateQueries({ queryKey: ["quality"] }); showToast("success", t(result.queued ? "检测已排队" : "已复用最近的检测结果")); }, onError: (error) => showToast("error", formatApiErrorMessage(error, t)) });
  const bulkCount = nodesData?.total ?? 0;
  const bulkScopeBlocked = mode === "error" || mode === "disabled" || mode === "circuit_open" || mode === "custom";
  const bulkScopeWider = hasUnsupportedFilters(params);
  const [bulkJobID, setBulkJobID] = useState("");
  const bulkJob = useMutation({ mutationFn: (request: { scope: IntelJobScope; count: number }) => createIntelJob({ kind: "full", scope: request.scope, force: true }), onSuccess: (response, request) => { void queryClient.invalidateQueries({ queryKey: ["intel-jobs"] }); setBulkJobID(response.job.id); showToast("success", t("已创建情报任务（预计 {{count}} 个节点）", { count: request.count })); }, onError: (error) => showToast("error", formatApiErrorMessage(error, t)) });
  const exportMutation = useMutation({ mutationFn: (format: NodeExportFormat) => exportNodes(format, nodeQuery), onSuccess: (result) => { const url = URL.createObjectURL(result.blob); const anchor = document.createElement("a"); anchor.href = url; anchor.download = result.fileName; anchor.click(); URL.revokeObjectURL(url); showToast("success", t("已导出 {{count}} 个节点", { count: result.exported })); }, onError: (error) => showToast("error", formatApiErrorMessage(error, t)) });
  const refresh = () => { void queryClient.invalidateQueries({ queryKey: ["nodes"] }); void queryClient.invalidateQueries({ queryKey: ["node"] }); void queryClient.invalidateQueries({ queryKey: ["platforms", "node-filter"] }); void queryClient.invalidateQueries({ queryKey: ["platforms", "node-filter-facets"] }); void queryClient.invalidateQueries({ queryKey: ["subscriptions", "node-filter"] }); void queryClient.invalidateQueries({ queryKey: ["intel", "checks"] }); void queryClient.invalidateQueries({ queryKey: ["quality"] }); };
  const copy = async (value: string) => { try { await navigator.clipboard.writeText(value); showToast("success", t("已复制")); } catch { showToast("error", t("无法复制，请手动选择文本")); } };

  const activeFilters = [
    ["status", mode !== "all" && mode !== "custom" ? t(healthLabels[mode] || mode) : "", t("状态")],
    ...(["enabled", "has_outbound", "circuit_open"] as const).map((key) => [key, mode === "custom" && params.get(key) ? t(params.get(key) === "true" ? "是" : "否") : "", t(key === "enabled" ? "节点启用" : key === "has_outbound" ? "可用出站" : "熔断")]),
    ["tag_keyword", keyword, t("关键词")],
    ["platform_id", filter.platform_id ? platforms.data?.items.find((item) => item.id === filter.platform_id)?.name || filter.platform_id : "", t("平台")],
    ["subscription_id", filter.subscription_id ? subscriptions.data?.find((item) => item.id === filter.subscription_id)?.name || filter.subscription_id : "", t("来源订阅")],
    ["protocol", filter.protocol ? nodeProtocolLabel(filter.protocol, t) : "", t("协议")],
    ["country", filter.country, t("情报确认国家")],
    ["region", filter.region ? `${filter.region.toUpperCase()} ${getRegionName(filter.region.toUpperCase()) || ""}`.trim() : "", t("出口探测地区")],
    ["latency_min", filter.latency_min ? `≥ ${filter.latency_min} ms` : "", t("参考延迟")],
    ["latency_max", filter.latency_max ? `< ${filter.latency_max} ms` : "", t("参考延迟")],
    ["has_egress_ip", filter.has_egress_ip ? t(filter.has_egress_ip === "true" ? "有出口 IP" : "无出口 IP") : "", t("出口测得状态")],
    ["egress_ip", filter.egress_ip, t("精确出口 IP")],
    ["ip_type", filter.ip_type ? nodeFilterValueLabel("ip_type", filter.ip_type, t) : "", t("IP 类型")],
    ["quality_state", filter.quality_state ? nodeFilterValueLabel("quality_state", filter.quality_state, t) : "", t("质量")],
    ["risk_grade", filter.risk_grade ? nodeFilterValueLabel("risk_grade", filter.risk_grade, t) : "", t("风险")],
    ["purity_band", filter.purity_band ? nodeFilterValueLabel("purity_band", filter.purity_band, t) : "", t("纯净度等级")],
    ["purity_state", filter.purity_state ? nodeFilterValueLabel("purity_state", filter.purity_state, t) : "", t("纯净度状态")],
    ["purity_reason", filter.purity_reason, t("纯净度原因")],
    ["purity_min", filter.purity_min ? `≥ ${filter.purity_min}` : "", t("纯净度下限")],
    ["purity_max", filter.purity_max ? `≤ ${filter.purity_max}` : "", t("纯净度上限")],
    ["verdict", filter.verdict ? nodeFilterValueLabel("verdict", filter.verdict, t) : "", t("判定")],
    ["confidence_min", filter.confidence_min ? nodeFilterValueLabel("confidence_min", filter.confidence_min, t) : "", t("最低置信度")],
    ["native", filter.native ? t(filter.native === "true" ? "是" : "否") : "", t("原生 IP")],
    ["asn", filter.asn, "ASN"],
    ["probed_since", filter.probed_since, t("探测时间")],
    ...selectedChecks.map((value) => {
      const id = value.split(":", 1)[0];
      return [`check:${id}`, checks.find((check) => check.id === id)?.name || id, t("服务可达筛选")];
    }),
  ].filter((item) => Boolean(item[1])) as Array<[string, string, ReactNode]>;
  const hasActiveFilters = activeFilters.length > 0;
  const qualityFilterCount = activeFilters.filter(([key]) => qualityFilterKeys.has(key) || key.startsWith("check:")).length;
  const totalPages = Math.max(1, Math.ceil((nodesData?.total ?? 0) / pageSize));
  const currentPage = Math.min(page, totalPages - 1);
  const canGoPrevious = nodesData?.has_previous ?? currentPage > 0;
  const canGoNext = nodesData?.has_next ?? currentPage < totalPages - 1;
  const selectedIndex = nodes.findIndex((node) => node.node_hash === selected);
  const regions = getAllRegions();
  const facets = nodeFacets.data;
  const facetRegions = new Set(facets?.regions ?? []);
  const regionItems = (facets?.regions ?? []).map((code) => {
    const region = regions.find((item) => item.code.toLowerCase() === code.toLowerCase());
    return region ?? { code: code.toUpperCase(), name: getRegionName(code.toUpperCase()) || code.toUpperCase() };
  });
  if (filter.region && !regionItems.some((region) => region.code.toLowerCase() === filter.region.toLowerCase())) {
    const selectedRegion = regions.find((region) => region.code.toLowerCase() === filter.region.toLowerCase());
    regionItems.push(selectedRegion ?? { code: filter.region.toUpperCase(), name: getRegionName(filter.region.toUpperCase()) || filter.region.toUpperCase() });
  }
  const facetSubscriptions = new Map((facets?.subscriptions ?? []).filter((source) => source.node_count > 0).map((source) => [source.id, source]));
  const sourceItems = (subscriptions.data ?? []).filter((source) => facetSubscriptions.has(source.id) || source.id === filter.subscription_id).map((source) => ({ id: source.id, label: source.enabled ? source.name : `${source.name} (${t("禁用")})` }));
  if (filter.subscription_id && !sourceItems.some((item) => item.id === filter.subscription_id)) sourceItems.push({ id: filter.subscription_id, label: filter.subscription_id });
  const available = (
    values: string[] | undefined,
    options: Array<{ id: string; label: string }>,
    selected = "",
    labelUnknown: (value: string) => string = (value) => value,
  ) => {
    const ids = new Set(values ?? []);
    const result = options.filter((option) => ids.has(option.id));
    for (const value of values ?? []) {
      if (!result.some((option) => option.id === value)) result.push({ id: value, label: labelUnknown(value) });
    }
    if (selected && !result.some((option) => option.id === selected)) {
      result.push(options.find((option) => option.id === selected) ?? { id: selected, label: labelUnknown(selected) });
    }
    return result;
  };
  const protocols = available(facets?.protocols, (facets?.protocols ?? []).map((id) => ({ id, label: nodeProtocolLabel(id, t) })), filter.protocol, (id) => nodeProtocolLabel(id, t));
  const healthOptions = (facets?.health_statuses ?? []).map(({ id, count }) => ({ id, label: `${t(healthLabels[id] ?? id)}（${count}）` }));
  if (mode === "all" && (facets?.total_nodes ?? 0) > 0) healthOptions.unshift({ id: "all", label: `${t("全部")}（${facets?.total_nodes ?? 0}）` });
  if (mode === "custom") healthOptions.push({ id: "custom", label: t("自定义") });
  const selectedHealthLabel = mode === "all" ? t("全部") : mode === "custom" ? t("自定义") : t(healthLabels[mode] ?? mode);
  if (mode !== "all" && !healthOptions.some((option) => option.id === mode)) healthOptions.push({ id: mode, label: selectedHealthLabel });
  const latencyPreset = nodeLatencyPreset(params);
  const latencyOptions = [
    ...(facets?.latency_presets.includes("excellent") ? [{ id: "excellent", label: t("优质 <150 ms") }] : []),
    ...(facets?.latency_presets.includes("usable") ? [{ id: "usable", label: t("可用 <300 ms") }] : []),
    ...(facets?.latency_presets.includes("slow") ? [{ id: "slow", label: t("较慢 ≥300 ms") }] : []),
  ];
  const selectedLatencyLabel = { excellent: t("优质 <150 ms"), usable: t("可用 <300 ms"), slow: t("较慢 ≥300 ms") }[latencyPreset];
  if (selectedLatencyLabel && !latencyOptions.some((option) => option.id === latencyPreset)) latencyOptions.push({ id: latencyPreset, label: selectedLatencyLabel });
  const showLatencyPreset = facets !== undefined && facets.total_nodes > 0 && (latencyOptions.length > 0 || latencyPreset !== "all");
  const qualityOptions = available(facets?.quality_states, nodeQualityStateOptions.map(({ id, label }) => ({ id, label: t(label) })), filter.quality_state);
  const ipTypeOptions = available(facets?.ip_types, nodeIPTypeOptions.map(({ id, label }) => ({ id, label: t(label) })), filter.ip_type);
  const purityOptions = available(facets?.purity_bands, nodePurityBandOptions.map(({ id, label }) => ({ id, label: t(label) })), filter.purity_band);
  const purityStateOptions = available(facets?.purity_states, nodePurityStateOptions.map(({ id, label }) => ({ id, label: t(label) })), filter.purity_state);
  const verdictOptions = available(facets?.verdicts, nodeVerdictOptions.map(({ id, label }) => ({ id, label: t(label) })), filter.verdict);
  const confidenceOptions = available(facets?.confidences, nodeConfidenceOptions.map(({ id, label }) => ({ id, label: t(label) })), filter.confidence_min);
  const nativeOptions = available(facets?.native_values, [{ id: "true", label: t("是") }, { id: "false", label: t("否") }], filter.native);
  const egressOptions = available(facets?.has_egress_ip.map(String), [{ id: "true", label: t("有出口 IP") }, { id: "false", label: t("无出口 IP") }], filter.has_egress_ip);
  const platformOptions = facets ? (platforms.data?.items ?? []).filter((item) => item.routable_node_count > 0 || item.id === filter.platform_id).map((item) => ({ id: item.id, label: item.name })) : [];
  const checkOptions = (facets?.checks ?? []).filter((check) => check.outcomes.includes("available")).map((check) => {
    const rule = checks.find((item) => item.id === check.id);
    return { id: check.id, label: rule?.name && rule.name !== rule.id ? `${rule.name} (${check.id})` : check.id };
  });
  for (const check of selectedChecks) {
    const id = check.split(":", 1)[0];
    if (checkOptions.some((option) => option.id === id)) continue;
    const rule = checks.find((item) => item.id === id);
    checkOptions.push({ id, label: rule?.name && rule.name !== rule.id ? `${rule.name} (${id})` : id });
  }
  const remainingCheckOptions = checkOptions.filter((option) => !selectedChecks.includes(`${option.id}:available`));

  const countryItems = available(facets?.countries, regions.map((region) => ({ id: region.code, label: region.name })), filter.country.toUpperCase());

  return (
      <WorkspacePage eyebrow="Inventory / node pool" title={t("节点") } meta={<StatusMark tone={validationError || nodesQuery.isError ? "warn" : nodesQuery.isSuccess ? "live" : "neutral"} label={validationError ? t("筛选条件无效") : nodesQuery.isError ? t("读取失败") : nodesQuery.isSuccess ? t("结果已同步") : t("等待结果")} />} actions={<><ControlButton variant="secondary" size="sm" onPress={refresh} loading={nodesQuery.isFetching}><RefreshCw size={14} aria-hidden />{t("刷新")}</ControlButton><ControlButton variant="secondary" size="sm" onPress={() => navigate(`${opsPaths.subscriptions}?create=1`)}><Download size={14} aria-hidden />{t("导入订阅")}</ControlButton></>}>
      <ToastContainer toasts={toasts} onDismiss={dismissToast} />
      <ControlTabs label={t("节点视图")} selectedKey={view} onSelectionChange={changeView} items={[{ id: "nodes", label: t("节点线路"), count: nodesData?.total }, { id: "exits", label: t("出口记录") }]} />

      {view === "exits" ? <WorkspaceCard eyebrow="Evidence / egress" title={t("出口记录")} description={t("查看出口质量和检测证据；详情动作由现有质量工作面提供。") }><ExitRecordsPanel /></WorkspaceCard> : (
        <>
          <WorkspaceCard
            title={t("节点筛选")}
            className="workspace-node-filters"
            meta={t("已应用 {{count}} 项条件", { count: activeFilters.length })}
            actions={hasActiveFilters ? <ControlButton variant="ghost" size="sm" onPress={clearFilters}>{t("清除全部")}</ControlButton> : undefined}
          >
            <div className="workspace-node-filters__grid workspace-node-filters__base">
              <ControlInput label={t("搜索节点") } value={keyword} onChange={(event) => update("tag_keyword", event.target.value)} placeholder={t("节点名称或标签")} className="workspace-node-filters__keyword" />
              {healthOptions.length > 0 || mode !== "all" ? <ControlSelect label={t("健康状态")} selectedKey={mode} disabled={!facets} items={healthOptions} onSelectionChange={(key) => update("status", key ?? "")} /> : null}
              {protocols.length > 0 ? <ControlSelect label={t("协议")} selectedKey={filter.protocol} disabled={!facets} items={[{ id: "", label: t("全部") }, ...protocols]} onSelectionChange={(key) => update("protocol", key ?? "")} /> : null}
              {sourceItems.length > 0 ? <ControlSelect label={t("来源订阅")} selectedKey={filter.subscription_id} items={[{ id: "", label: t("全部订阅来源") }, ...sourceItems]} hint={subscriptions.isError ? t("订阅来源读取失败，请刷新重试。") : undefined} onSelectionChange={(key) => update("subscription_id", key ?? "")} /> : null}
              {platformOptions.length > 0 || filter.platform_id ? <ControlSelect label={t("路由平台")} hint={t("按平台路由候选池筛选；不代表已解锁平台服务。")} selectedKey={filter.platform_id} disabled={!facets} items={[{ id: "", label: t("全部平台") }, ...platformOptions]} onSelectionChange={(key) => update("platform_id", key ?? "")} /> : null}
            </div>
            <section className="workspace-node-filters__group" aria-label={t("出口与位置")}>
              <h3>{t("出口与位置")}</h3>
              <p className="workspace-node-filters__hint">{t("出口探测地区无需已有情报；情报确认国家仅匹配有效情报，同时选择时取交集。")}</p>
              <div className="workspace-node-filters__grid">
                {regionItems.length > 0 ? <ControlSelect label={t("出口探测地区")} selectedKey={filter.region.toLowerCase()} items={[{ id: "", label: t("全部国家 / 地区") }, ...regionItems.map((region) => ({ id: region.code.toLowerCase(), label: region.name }))]} onSelectionChange={(key) => update("region", key ?? "")} /> : null}
                {countryItems.length > 0 || filter.country ? <ControlSelect label={t("情报确认国家")} selectedKey={filter.country.toUpperCase()} disabled={!facets} items={[{ id: "", label: t("全部国家 / 地区") }, ...countryItems]} onSelectionChange={(key) => update("country", key ?? "")} /> : null}
                {egressOptions.length > 0 ? <ControlSelect label={t("出口测得状态")} selectedKey={filter.has_egress_ip} disabled={!facets} items={[{ id: "", label: t("全部") }, ...egressOptions]} onSelectionChange={(key) => update("has_egress_ip", key ?? "")} /> : null}
                <ControlInput label={t("出口 IP")} value={filter.egress_ip} onChange={(event) => update("egress_ip", event.target.value)} placeholder={t("不限，或填精确 IP")} hint={t("填写地址会选择有出口 IP；选择无出口 IP 会清除地址。")} />
              </div>
              <div className="workspace-node-shortcuts" role="group" aria-label={t("常用地区")}>
                {commonRegions.some((code) => facetRegions.has(code.toLowerCase()) || filter.region.toUpperCase() === code) ? <><span>{t("常用地区")}</span>{commonRegions.filter((code) => facetRegions.has(code.toLowerCase()) || filter.region.toUpperCase() === code).map((code) => <ControlButton key={code} variant={filter.region.toUpperCase() === code ? "secondary" : "ghost"} size="sm" aria-pressed={filter.region.toUpperCase() === code} onPress={() => update("region", filter.region.toUpperCase() === code ? "" : code.toLowerCase())}>{code} {getRegionName(code)}</ControlButton>)}</> : null}
              </div>
            </section>
            <section className="workspace-node-filters__group" aria-label={t("参考延迟")}>
              <h3>{t("参考延迟")}</h3>
              <p className="workspace-node-filters__hint">{t("按参考域名的平均延迟筛选；未测得延迟时不匹配区间。")}</p>
              <div className="workspace-node-filters__latency">
                {showLatencyPreset ? <ControlSelect label={t("快捷区间")} selectedKey={editingLatency ? "custom" : latencyPreset} disabled={!facets} items={[{ id: "all", label: t("全部") }, ...latencyOptions, { id: "custom", label: t("自定义区间") }]} onSelectionChange={(key) => {
                  setEditingLatency(key === "custom");
                  if (key !== "custom") setParams((previous) => updateNodeLatencyPreset(previous, key || "all"), { replace: true, state: location.state });
                }} /> : null}
                <ControlInput label={t("延迟下限（ms，含）")} type="number" min="0" max="3600000" step="any" value={filter.latency_min} onChange={(event) => { setEditingLatency(true); update("latency_min", event.target.value); }} />
                <ControlInput label={t("延迟上限（ms，不含）")} type="number" min="0" max="3600000" step="any" value={filter.latency_max} onChange={(event) => { setEditingLatency(true); update("latency_max", event.target.value); }} />
              </div>
            </section>
            <Disclosure
              title={t("质量、能力与检测")}
              meta={qualityFilterCount ? t("已应用 {{count}} 项条件", { count: qualityFilterCount }) : t("可选")}
              open={qualityExpanded ?? qualityFilterCount > 0}
              onOpenChange={setQualityExpanded}
            >
            <div className="workspace-node-filters__grid">
              {ipTypeOptions.length > 0 ? <ControlSelect label={t("IP 类型")} selectedKey={filter.ip_type} disabled={!facets} items={[{ id: "", label: t("全部") }, ...ipTypeOptions]} onSelectionChange={(key) => update("ip_type", key ?? "")} /> : null}
              {qualityOptions.length > 0 ? <ControlSelect label={t("质量状态")} selectedKey={filter.quality_state} disabled={!facets} items={[{ id: "", label: t("全部") }, ...qualityOptions]} onSelectionChange={(key) => update("quality_state", key ?? "")} /> : null}
              {purityStateOptions.length > 0 ? <ControlSelect label={t("纯净度状态")} selectedKey={filter.purity_state} disabled={!facets} items={[{id:"",label:t("全部")},...purityStateOptions]} onSelectionChange={key => update("purity_state",key ?? "")}/> : null}
              {purityOptions.length > 0 ? <ControlSelect label={t("纯净度等级")} selectedKey={filter.purity_band} disabled={!facets} items={[{ id: "", label: t("全部") }, ...purityOptions]} onSelectionChange={(key) => update("purity_band", key ?? "")} /> : null}
              <ControlInput label={t("纯净度下限") } type="number" min="0" max="100" value={filter.purity_min} onChange={(event) => update("purity_min", event.target.value)} />
              <ControlInput label={t("纯净度上限") } type="number" min="0" max="100" value={filter.purity_max} onChange={(event) => update("purity_max", event.target.value)} />
              {verdictOptions.length > 0 ? <ControlSelect label={t("判定")} selectedKey={filter.verdict} disabled={!facets} items={[{ id: "", label: t("全部") }, ...verdictOptions]} onSelectionChange={(key) => update("verdict", key ?? "")} /> : null}
              {confidenceOptions.length > 0 ? <ControlSelect label={t("最低置信度")} selectedKey={filter.confidence_min} disabled={!facets} items={[{ id: "", label: t("全部") }, ...confidenceOptions]} onSelectionChange={(key) => update("confidence_min", key ?? "")} /> : null}
              {nativeOptions.length > 0 ? <ControlSelect label={t("原生 IP")} selectedKey={filter.native} disabled={!facets} items={[{ id: "", label: t("全部") }, ...nativeOptions]} onSelectionChange={(key) => update("native", key ?? "")} /> : null}
              <ControlInput label="ASN" type="number" min="1" max="4294967295" value={filter.asn} onChange={(event) => update("asn", event.target.value)} />
              <ControlInput label={t("探测时间") } type="datetime-local" hint={t("按本地时间筛选最近延迟探测尝试。")} value={filter.probed_since} onChange={(event) => update("probed_since", event.target.value)} />
              {remainingCheckOptions.length > 0 ? <ControlSelect label={t("服务可达筛选")} selectedKey="" disabled={!facets} items={[{ id: "", label: t("添加服务筛选") }, ...remainingCheckOptions]} onSelectionChange={(key) => { if (key) update("capability", key); }} /> : null}

            </div>
            </Disclosure>
            {hasActiveFilters ? <div className="workspace-active-filters" aria-label={t("当前筛选")}>{activeFilters.map(([key, value, label]) => <FilterChip key={`${key}-${value}`} label={`${label}: ${value}`} onRemove={() => update(key, "")} />)}</div> : null}
            {validationError ? <p role="alert" className="workspace-form-error">{t(validationError)}</p> : null}
          </WorkspaceCard>
          {nodeFacets.isError ? <p role="alert" className="workspace-form-error">{t("节点筛选候选项读取失败，请刷新或重试。")} <ControlButton variant="ghost" size="sm" onPress={() => void nodeFacets.refetch()} loading={nodeFacets.isFetching}>{t("重试候选读取")}</ControlButton></p> : null}
          {facets?.truncated ? <p role="status" className="workspace-node-facets-status">{t("已扫描 {{scanned}} / {{total}} 个节点；候选项和计数仅覆盖已扫描范围。", { scanned: facets.scanned.toLocaleString(), total: facets.total_nodes.toLocaleString() })}</p> : null}
          <WorkspaceCard headerless eyebrow="Query result" title={t("节点对象") } meta={nodesData ? t("{{count}} 个结果", { count: nodesData.total }) : t("未加载")} description={t("查看节点的协议、地区、出口、延迟和纯净度，选择节点查看详情。") } actions={<div className="workspace-list-actions"><ControlSelect aria-label={t("排序字段")} selectedKey={sort} items={Object.entries(sortLabels).map(([value, label]) => ({ id: value, label: t(label) }))} onSelectionChange={(key) => { if (key !== null) changeSort(key); }} /><ControlButton variant="ghost" size="sm" onPress={() => update("order", order === "asc" ? "desc" : "asc")}><ArrowDownUp size={14} aria-hidden />{order === "asc" ? t("升序") : t("降序")}</ControlButton><ControlSelect aria-label={t("导出格式")} selectedKey={exportFormat} items={NODE_EXPORT_FORMATS.map((format) => ({ id: format, label: t(exportLabels[format]) }))} onSelectionChange={(key) => { const next = NODE_EXPORT_FORMATS.find((format) => format === key); if (next) setExportFormat(next); }} /><ControlButton variant="secondary" size="sm" isDisabled={Boolean(validationError) || nodesQuery.isError || nodesQuery.isLoading} onPress={() => exportMutation.mutate(exportFormat)} loading={exportMutation.isPending}><Download size={14} aria-hidden />{t("导出")}</ControlButton></div>}>
            <div className="workspace-node-bulkbar"><span>{bulkScopeWider && !bulkScopeBlocked ? t("当前条件不支持批量情报，请移除不支持的筛选后再执行。") : t("批量情报只对当前筛选结果中的健康节点执行。")}</span>{bulkJobID ? <ControlButton variant="ghost" size="sm" onPress={() => navigate(opsPaths.jobs)}>{t("查看检测任务")}<ArrowUpRight size={14} aria-hidden /></ControlButton> : null}<ControlButton variant="secondary" size="sm" isDisabled={Boolean(validationError) || nodesQuery.isError || nodesQuery.isLoading || bulkScopeWider || bulkScopeBlocked || bulkCount === 0} onPress={() => bulkJob.mutate({ scope: buildBulkIntelScope(params), count: bulkCount })} loading={bulkJob.isPending}><Radar size={14} aria-hidden />{t("批量拉取情报")} <span className="workspace-mono">{bulkCount}</span></ControlButton></div>
            {nodesQuery.isError && !nodesData ? <EmptyWorkState embedded icon={<Radio size={20} />} title={t("节点数据读取失败")} detail={formatApiErrorMessage(nodesQuery.error, t)} action={<ControlButton size="sm" variant="secondary" onPress={() => void nodesQuery.refetch()}>{t("重试")}</ControlButton>} /> : null}
            {nodesQuery.isLoading && !nodesData ? <div className="workspace-register-state"><span className="workspace-spinner" aria-hidden />{t("正在读取节点")}</div> : null}
            {!validationError && !nodesQuery.isLoading && !nodesQuery.isError && nodes.length === 0 ? <EmptyWorkState embedded icon={<Radio size={20} />} title={hasActiveFilters ? t("没有匹配的节点") : t("还没有节点")} detail={hasActiveFilters ? t("请移除部分筛选后重试。") : t("添加订阅后，节点会出现在这里。")} action={hasActiveFilters ? <ControlButton variant="secondary" size="sm" onPress={clearFilters}>{t("清除筛选")}</ControlButton> : <ControlButton variant="primary" size="sm" onPress={() => navigate(`${opsPaths.subscriptions}?create=1`)}>{t("添加订阅")}</ControlButton>} /> : null}
            {nodes.length > 0 ? <ObjectList className="workspace-node-list">
              {nodes.map((node) => {
                const state = nodeState(node);
                const intel = node.intel;
                const locationLabel = [intel?.country || node.region, intel?.city || intel?.colo].filter(Boolean).join(" · ") || t("位置未知");
                const score = typeof intel?.purity_score === "number" ? String(intel.purity_score) : t("未评估");
                return <ObjectRow key={node.node_hash} active={selected === node.node_hash} onClick={() => open(node.node_hash)} leading={<Network size={14} />} title={nameOf(node)} subtitle={nodeProtocolLabel(node.protocol || "") || t("协议未知")} facts={<><span>{locationLabel}</span><span>{node.egress_ip || t("无出口")}</span><span>{node.reference_latency_ms == null ? "—" : `${Math.round(node.reference_latency_ms)} ms`}</span><span>{t("纯净度")} {score}</span><NodeTransportWarning node={node} /></>} status={<StatusMark tone={toneForState(state.tone)} label={t(state.label)} />} action={<ArrowRight size={14} aria-hidden />} />;
              })}
            </ObjectList> : null}
            <div className="workspace-pagination"><span>{!validationError && nodesData ? <>{t("第 {{page}} / {{pages}} 页 · {{start}}-{{end}} / {{total}}", { page: currentPage + 1, pages: totalPages, start: nodesData.total ? currentPage * pageSize + 1 : 0, end: Math.min((currentPage + 1) * pageSize, nodesData.total), total: nodesData.total })}{nodesData.scanned !== undefined ? ` · 已扫描 ${nodesData.scanned.toLocaleString()}` : null}</> : ""}</span><div><ControlSelect aria-label={t("每页") } selectedKey={String(pageSize)} items={sizes.map((size) => ({ id: String(size), label: `${size} / ${t("页")}` }))} onSelectionChange={(key) => { if (key !== null) update("size", key); }} /><ControlButton variant="ghost" size="sm" isIconOnly aria-label={t("上一页")} isDisabled={Boolean(validationError) || nodesQuery.isFetching || !canGoPrevious} onPress={() => goToPage(currentPage - 1, "previous")}><ArrowLeft size={15} /></ControlButton><ControlButton variant="ghost" size="sm" isIconOnly aria-label={t("下一页")} isDisabled={Boolean(validationError) || nodesQuery.isFetching || !canGoNext} onPress={() => goToPage(currentPage + 1, "next")}><ArrowRight size={15} /></ControlButton></div></div>
          </WorkspaceCard>
        </>
      )}

      <InspectorDrawer open={Boolean(selected)} onOpenChange={(openState) => { if (!openState) close(); }} title={detail ? nameOf(detail) : selected.slice(0, 12)} eyebrow={t("Node inspector")} footer={detail ? <div className="workspace-drawer-actions"><div><ControlButton variant="ghost" size="sm" isIconOnly aria-label={t("上一个节点")} isDisabled={selectedIndex <= 0} onPress={() => update("selected", nodes[selectedIndex - 1]?.node_hash || "")}><ArrowLeft size={15} /></ControlButton><ControlButton variant="ghost" size="sm" isIconOnly aria-label={t("下一个节点")} isDisabled={selectedIndex < 0 || selectedIndex >= nodes.length - 1} onPress={() => update("selected", nodes[selectedIndex + 1]?.node_hash || "")}><ArrowRight size={15} /></ControlButton></div><div><ControlButton variant="ghost" size="sm" isIconOnly aria-label={t("打开完整页面")} onPress={() => navigate(`${opsPaths.nodes}/${detail.node_hash}`, { state: { returnTo: location.pathname + location.search, fromList: true } })}><ExternalLink size={15} /></ControlButton><ControlButton variant="secondary" size="sm" isDisabled={qualityProbe.isPending || !detail.has_outbound || qualityStatus.data?.enabled === false} onPress={() => qualityProbe.mutate(detail.node_hash)} loading={qualityProbe.isPending}><ShieldCheck size={14} aria-hidden />{t("更新网络特征")}</ControlButton><ControlButton variant="secondary" size="sm" isDisabled={probe.isPending || !detail.has_outbound} onPress={() => probe.mutate({ hash: detail.node_hash, kind: "egress" })}><Globe2 size={14} aria-hidden />{t("出口探测")}</ControlButton><ControlButton variant="secondary" size="sm" isDisabled={probe.isPending || !detail.has_outbound} onPress={() => probe.mutate({ hash: detail.node_hash, kind: "latency" })}><Zap size={14} aria-hidden />{t("延迟探测")}</ControlButton></div></div> : undefined}>
        {detailQuery.isLoading && !detail ? <div className="workspace-register-state"><span className="workspace-spinner" aria-hidden />{t("正在读取节点详情")}</div> : null}
        {detailQuery.isError ? <EmptyWorkState embedded icon={<Radio size={20} />} title={t("节点详情读取失败")} action={<ControlButton size="sm" variant="secondary" onPress={() => void detailQuery.refetch()}>{t("重试")}</ControlButton>} /> : null}
        {detail ? <div className="workspace-node-detail">
          <div className="workspace-node-detail__identity"><div className="workspace-node-detail__mark"><Network size={17} /></div><div><strong>{nameOf(detail)}</strong><span>{detail.node_hash}</span></div><StatusMark tone={toneForState(nodeState(detail).tone)} label={t(nodeState(detail).label)} /></div>
          <DetailSection title={t("出口与运行状态")}><dl className="workspace-detail-facts"><DetailFact label={t("连接协议")} value={nodeProtocolLabel(detail.protocol || "") || t("未知")} /><DetailFact label={t("出口 IP")} value={<span className="workspace-inline-value"><code>{detail.egress_ip || "—"}</code>{detail.egress_ip ? <ControlButton variant="ghost" size="sm" isIconOnly aria-label={t("复制出口 IP")} onPress={() => void copy(detail.egress_ip || "")}><Copy size={14} /></ControlButton> : null}</span>} mono /><DetailFact label={t("地区")} value={detail.region ? getRegionName(detail.region.toUpperCase()) : "—"} /><DetailFact label={t("参考延迟")} value={detail.reference_latency_ms == null ? "—" : `${Math.round(detail.reference_latency_ms)} ms`} mono /><DetailFact label={t("连续失败")} value={detail.failure_count} mono /><DetailFact label={t("最近出口更新")} value={formatDateTime(detail.last_egress_update || "")} mono /><DetailFact label={t("创建时间")} value={formatDateTime(detail.created_at)} mono /></dl>{detail.last_error ? <p className="workspace-node-error">{detail.last_error}</p> : null}</DetailSection>
          <DetailSection title={t("节点隐私准入")}><NodePrivacyFacts node={detail} /></DetailSection>
          <DetailSection title={t("质量与风险")}><QualityDetails summary={detail.quality} nodeHash={detail.node_hash} nodeIP={detail.egress_ip} nodeReady={detail.has_outbound} /></DetailSection>
          <DetailSection title={t("纯净度与情报")}><NodeIntelPanel intel={detail.intel} nodeHash={detail.node_hash} ready={detail.has_outbound} notify={showToast} /></DetailSection>
          {detail.tags.some(({ tag }) => tag.trim()) ? <DetailSection title={t("节点标签")}><div className="workspace-node-tags">{[...new Set(detail.tags.map(({ tag }) => tag.trim()).filter(Boolean))].map((tag) => <span key={tag}>{tag}</span>)}</div></DetailSection> : null}
        </div> : null}
      </InspectorDrawer>
    </WorkspacePage>
  );
}
