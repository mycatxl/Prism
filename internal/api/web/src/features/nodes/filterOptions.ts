import { confidenceLabels, riskLabels, stateLabels, typeLabels, verdictLabels, purityBands } from "./quality/presentation";

export const nodeIPTypeOptions = Object.entries(typeLabels).map(([id, label]) => ({ id, label }));

export const nodeQualityStateOptions = Object.entries({
  unobserved: "尚无质量资料",
  pending: stateLabels.pending,
  partial: "评估部分完成",
  valid: stateLabels.valid,
  stale: stateLabels.stale,
  conflicting: stateLabels.conflicting,
  unsupported: stateLabels.unsupported,
}).map(([id, label]) => ({ id, label }));

export const nodeRiskGradeOptions = Object.entries({
  unknown: "评级未知",
  low: "较低风险",
  moderate: "一般风险",
  high: "较高风险",
  severe: "严重风险",
  review: "需要复核",
}).map(([id, label]) => ({ id, label }));

export const nodeVerdictOptions = Object.entries(verdictLabels).map(([id, label]) => ({ id, label }));

export const nodePurityBandOptions = [
  { id: "unknown", label: "未评估" },
  ...purityBands.map(({ id, label }) => ({ id, label })),
  { id: "review", label: "人工复核" },
];

export const nodeConfidenceOptions = ["low", "medium", "high"].map((id) => ({
  id,
  label: confidenceLabels[id],
}));

export const nodeRiskGradeLabels: Record<string, string> = {
  ...riskLabels,
  review: "需要复核",
};

export const nodePurityStateOptions = [
  { id: "rated", label: "已评分" },
  { id: "unrated", label: "未评分" },
];

export function nodeProtocolLabel(id: string, translate: (label: string) => string = (label) => label): string {
  const labels: Record<string, string> = {
    shadowsocks: "Shadowsocks", vmess: "VMess", vless: "VLESS", trojan: "Trojan",
    hysteria: "Hysteria", hysteria2: "Hysteria 2", tuic: "TUIC", wireguard: "WireGuard",
    shadowtls: "ShadowTLS", socks: "SOCKS", http: "HTTP", ssh: "SSH", anytls: "AnyTLS",
    ss: "Shadowsocks", ssr: "ShadowsocksR", socks5: "SOCKS5", socks5h: "SOCKS5",
    hy2: "Hysteria 2", wg: "WireGuard", direct: "直连", tor: "Tor", snell: "Snell",
    "openvpn-client": "OpenVPN", openconnect: "OpenConnect", mieru: "Mieru", masque: "MASQUE",
  };
  return labels[id] ? translate(labels[id]) : id.replaceAll("-", " ").replace(/\b\w/g, (letter) => letter.toUpperCase());
}

export function nodeFilterValueLabel(key: string, value: string, translate: (label: string) => string = (label) => label): string {
  const options = key === "ip_type" ? nodeIPTypeOptions
    : key === "quality_state" ? nodeQualityStateOptions
    : key === "risk_grade" ? nodeRiskGradeOptions
    : key === "purity_band" ? nodePurityBandOptions
    : key === "purity_state" ? nodePurityStateOptions
    : key === "verdict" ? nodeVerdictOptions
    : key === "confidence_min" ? nodeConfidenceOptions
    : [];
  const option = options.find((candidate) => candidate.id === value);
  const label = option?.label ?? nodeRiskGradeLabels[value] ?? value;
  return translate(label);
}
