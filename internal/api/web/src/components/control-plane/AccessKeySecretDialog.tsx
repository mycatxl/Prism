import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { useI18n } from "../../i18n";
import { useClearCredentialInput } from "../../hooks/useClearCredentialInput";
import { copyToClipboard } from "../../lib/clipboard";
import { ControlButton, ControlCheckbox, ControlInput, InspectorDrawer } from "./Primitives";

/** Mount with the public key ID as React's key so every issuance starts fresh. */
export function AccessKeySecretDialog({ credential, onClose }: { credential: string; onClose: () => void }) {
  const { t } = useI18n();
  const [saved, setSaved] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const [credentialInput, clearCredential] = useClearCredentialInput(credential);
  const close = () => {
    clearCredential();
    onClose();
  };
  const copy = async () => {
    const ok = await copyToClipboard(credential);
    setCopied(ok);
    setCopyError(ok ? "" : t("复制失败，请手动选择复制"));
  };
  return (
    <InspectorDrawer
      open={Boolean(credential)}
      onOpenChange={(open) => { if (!open && saved) close(); }}
      dismissible={saved}
      title={t("密钥凭据已生成")}
      footer={<ControlButton variant="primary" size="sm" isDisabled={!saved} onPress={close}>{t("我已保存，关闭")}</ControlButton>}
    >
      <div className="workspace-form-stack">
        <p className="workspace-notice workspace-notice--warn">{t("完整凭据仅在本次创建后显示。请保存到密码管理器或客户端配置，关闭后无法找回。")}</p>
        <ControlInput ref={credentialInput} label={t("明文访问凭据")} readOnly value={credential} autoComplete="off" spellCheck={false} onFocus={(event) => event.currentTarget.select()} />
        <ControlButton variant="secondary" size="sm" onPress={() => void copy()}>{copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />}{copied ? t("已复制") : t("复制")}</ControlButton>
        {copyError ? <p role="alert" className="workspace-form-error">{copyError}</p> : null}
        <p className="workspace-field-note">{t("丢失凭据后需要创建替代密钥；配置并验证新凭据后，再删除旧密钥。")}</p>
        <ControlCheckbox label={t("我已将完整凭据保存到安全位置")} isSelected={saved} onChange={setSaved} />
      </div>
    </InspectorDrawer>
  );
}
