import type { NodeListFilters } from "./types";
import { parseIntegerInput } from "../../lib/numbers";

const booleanValue = (value: string | null) => value === "true" ? true : value === "false" ? false : undefined;

export function nodeHealthFilters(params: URLSearchParams): Pick<NodeListFilters, "enabled" | "has_outbound" | "circuit_open"> {
  const status = params.get("status");
  if (!status) return { enabled: booleanValue(params.get("enabled")), has_outbound: booleanValue(params.get("has_outbound")), circuit_open: booleanValue(params.get("circuit_open")) };
  return {
    enabled: status === "disabled" ? false : status !== "all" ? true : undefined,
    has_outbound: status === "error" ? false : status === "healthy" || status === "circuit_open" ? true : undefined,
    circuit_open: status === "healthy" ? false : status === "circuit_open" ? true : undefined,
  };
}

export function nodeHealthMode(params: URLSearchParams): string {
  if (params.get("status")) return params.get("status")!;
  const current = JSON.stringify(nodeHealthFilters(params));
  for (const status of ["all", "healthy", "circuit_open", "error", "disabled"]) {
    if (JSON.stringify(nodeHealthFilters(new URLSearchParams({ status }))) === current) return status;
  }
  return "custom";
}

export function nodeAvailableCheckFilters(params: URLSearchParams): string[] {
  const raw = [...params.getAll("check"), ...(params.get("capability") ? [`${params.get("capability")}:available`] : [])];
  return [...new Set(raw.flatMap((value) => {
    const separator = value.indexOf(":");
    if (separator <= 0 || value.slice(separator + 1).trim().toLowerCase() !== "available") return [];
    const id = value.slice(0, separator).trim().toLowerCase();
    return /^[a-z0-9_-]{1,64}$/.test(id) ? [`${id}:available`] : [];
  }))];
}

export function nodeCheckFilterError(params: URLSearchParams): string {
  const capability = params.get("capability")?.trim();
  if (capability && !/^[a-z0-9_-]{1,64}$/i.test(capability)) return "服务筛选条件无效。";

  const checks = new Set<string>();
  for (const value of params.getAll("check")) {
    const separator = value.indexOf(":");
    if (separator <= 0 || value.indexOf(":", separator + 1) !== -1) return "服务筛选条件无效。";
    const id = value.slice(0, separator).trim().toLowerCase();
    if (!/^[a-z0-9_-]{1,64}$/.test(id)) return "服务筛选条件无效。";
    if (value.slice(separator + 1).trim().toLowerCase() !== "available") return "服务筛选仅支持可用状态。";
    checks.add(id);
  }
  if (capability) checks.add(capability.toLowerCase());
  if (checks.size > 20) return "服务筛选数量不能超过 20 项。";
  return "";
}

export function updateNodeFilterParams(params: URLSearchParams, key: string, value: string): URLSearchParams {
  const next = new URLSearchParams(params);
  if (key === "egress_ip") value = value.trim();
  if (key === "country") value = value.trim().toUpperCase();
  if (key === "capability") {
    next.delete("capability");
    const selected = nodeAvailableCheckFilters(next);
    next.delete("check");
    if (value) {
      const id = value.trim().toLowerCase();
      if (id && !selected.includes(`${id}:available`)) selected.push(`${id}:available`);
    } else {
      selected.length = 0;
    }
    for (const check of selected) next.append("check", check);
  } else if (key === "check") {
    next.delete("check");
    next.delete("capability");
    if (value) {
      const id = value.trim().split(":", 2)[0];
      if (id) next.set("check", `${id}:available`);
    }
  } else if (value) next.set(key, value); else next.delete(key);
  if (key === "tag_keyword") next.delete("tag");
  if (key === "status") for (const alias of ["enabled", "has_outbound", "circuit_open"]) next.delete(alias);
  if (["enabled", "has_outbound", "circuit_open"].includes(key)) next.delete("status");
  if (key === "has_egress_ip" && value === "false") next.delete("egress_ip");
  if (key === "egress_ip" && value.trim()) next.set("has_egress_ip", "true");
  if (key === "purity_state" && value !== "unrated") next.delete("purity_reason");
  if (key !== "page" && key !== "selected") { next.delete("page"); next.delete("cursor"); }
  return next;
}

export function removeNodeAvailableCheckFilter(params: URLSearchParams, checkID: string): URLSearchParams {
  const next = new URLSearchParams(params);
  const target = `${checkID.trim().toLowerCase()}:available`;
  const remaining = nodeAvailableCheckFilters(next).filter((check) => check !== target);
  next.delete("check");
  next.delete("capability");
  for (const check of remaining) next.append("check", check);
  next.delete("page");
  next.delete("cursor");
  return next;
}

export function nodeLatencyPreset(params: URLSearchParams): string {
  const min = params.get("latency_min") || "";
  const max = params.get("latency_max") || "";
  if (!min && !max) return "all";
  if (!min && max === "150") return "excellent";
  if (!min && max === "300") return "usable";
  if (min === "300" && !max) return "slow";
  return "custom";
}

export function updateNodeLatencyPreset(params: URLSearchParams, preset: string): URLSearchParams {
  const next = updateNodeFilterParams(params, "latency_min", preset === "slow" ? "300" : "");
  return updateNodeFilterParams(next, "latency_max", preset === "excellent" ? "150" : preset === "usable" ? "300" : "");
}

export function nodeFilterError(filter: Record<string, string>): string {
  if (filter.status && !["all", "healthy", "circuit_open", "error", "disabled"].includes(filter.status)) return "健康状态筛选无效。";
  for (const key of ["purity_min", "purity_max"]) {
    const value = filter[key];
    if (value && parseIntegerInput(value, 0, 100) === null) return "纯净度必须是 0–100 的整数。";
  }
  if (filter.purity_min && filter.purity_max && Number(filter.purity_min) > Number(filter.purity_max)) return "纯净度下限不能大于上限。";
  for (const key of ["latency_min", "latency_max"]) {
    const value = filter[key];
    if (value && (!/^(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(value.trim()) || !Number.isFinite(Number(value)) || Number(value) < 0 || Number(value) > 3_600_000)) return "延迟必须是 0–3600000 毫秒的有效数值。";
  }
  if (filter.latency_min && filter.latency_max && Number(filter.latency_min) >= Number(filter.latency_max)) return "延迟下限必须小于上限。";
  for (const key of ["has_egress_ip", "enabled", "has_outbound", "circuit_open", "native"]) {
    if (filter[key] && !["true", "false"].includes(filter[key])) return "状态筛选必须为是或否。";
  }
  if (filter.has_egress_ip === "false" && filter.egress_ip?.trim()) return "无出口 IP 与精确出口地址不能同时筛选。";
  for (const key of ["region", "country"]) {
    if (filter[key] && !/^[a-z]{2}$/i.test(filter[key].trim())) return "请选择两位国家或地区代码。";
  }
  if (filter.asn && parseIntegerInput(filter.asn, 1, 4294967295) === null) return "ASN 必须是 1–4294967295 的整数。";
  if (filter.probed_since && !Number.isFinite(new Date(filter.probed_since).getTime())) return "请选择有效的探测时间。";
  return "";
}
