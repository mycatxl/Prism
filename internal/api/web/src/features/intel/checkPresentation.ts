const serviceNames: Record<string, string> = {
  chatgpt: "ChatGPT",
  claude: "Claude",
  gemini: "Gemini",
  google_captcha: "Google Search",
  netflix: "Netflix",
  smtp25: "SMTP 25",
  tiktok: "TikTok",
  youtube_premium: "YouTube Premium",
};

export function checkServiceName(checkID: string): string {
  return serviceNames[checkID] ?? checkID;
}

const outcomeLabels: Record<string, string> = {
  available: "可访问",
};

export function checkOutcomeLabel(_checkID: string, outcome?: string): string {
  return outcome === "available" ? outcomeLabels.available : "";
}

export function checkOutcomeOptions() {
  return [{ id: "available", label: outcomeLabels.available }];
}
