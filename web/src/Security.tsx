import {
  Copy,
  EyeOff,
  KeyRound,
  Link2,
  RefreshCw,
  ShieldCheck,
  Smartphone,
} from "lucide-react";
import { Icon } from "./Icon";
import { useState } from "react";
import { Alert, Button, TextField, TextArea, Badge } from "@fastrd/ui-react";
import { useConfirm } from "./Confirm";
import type { Me } from "./types";
import { QRCodeSVG } from "qrcode.react";

export function Security({
  me,
  api,
  busy,
  run,
  refresh,
  onNotice,
  onPasswordChanged,
}: {
  me: Me;
  api: <T>(path: string, body?: unknown) => Promise<T>;
  busy: boolean;
  run: (work: () => Promise<void>) => Promise<void>;
  refresh: () => Promise<void>;
  onNotice: (message: string) => void;
  onPasswordChanged: () => void;
}) {
  const confirm = useConfirm();
  const [uri, setUri] = useState("");
  const [enrollmentCode, setEnrollmentCode] = useState("");
  const [recovery, setRecovery] = useState<string[]>([]);
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [changeCode, setChangeCode] = useState("");
  const [issuedKey, setIssuedKey] = useState("");
  async function copyKey(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      onNotice("登录密钥已复制");
    } catch {
      onNotice("复制失败，请手动选择密钥复制");
    }
  }
  return (
    <>
      <div className="security-summary">
        <div>
          <span>当前身份</span>
          <strong>{me.user.name}</strong>
          <small>{me.user.role === "admin" ? "管理员" : "成员"}</small>
        </div>
        <div>
          <span>双重验证</span>
          <Badge tone={me.mfa_enabled ? "success" : "warning"}>
            {me.mfa_enabled ? "已启用" : "建议启用"}
          </Badge>
          <small>保护登录与敏感操作</small>
        </div>
        <div>
          <span>账号归属</span>
          <strong>项目独立管理</strong>
          <small>认证关联不合并账号与内容</small>
        </div>
      </div>
      <div className="grid security-grid">
        <div className="security-column">
          <section>
            <h2 className="icon-heading">
              <Icon icon={KeyRound} size={18} />
              {me.password_enabled ? "修改 FastCAS 密码" : "设置 FastCAS 密码"}
            </h2>
            <p>
              修改后会退出所有 FastCAS 会话和已关联项目中的 FastCAS
              登录。本地项目密码不变。
            </p>
            {!me.password_enabled && (
              <p>
                当前账号尚未设置 FastCAS 密码，请在近期验证身份后设置。设置后即可使用邮箱与密码登录。
              </p>
            )}
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void run(async () => {
                  if (newPassword !== confirmPassword)
                    throw new Error("两次输入的新密码不一致");
                  await api("/me/password", {
                    current_password: currentPassword,
                    new_password: newPassword,
                    code: changeCode,
                  });
                  setCurrentPassword("");
                  setNewPassword("");
                  setConfirmPassword("");
                  setChangeCode("");
                  onPasswordChanged();
                  onNotice("FastCAS 密码已更新，请使用新密码重新登录");
                });
              }}
            >
              {me.password_enabled && (
                <label>
                  原 FastCAS 密码
                  <TextField
                    type="password"
                    autoComplete="current-password"
                    required
                    value={currentPassword}
                    onChange={(e) => setCurrentPassword(e.target.value)}
                  />
                </label>
              )}
              <label>
                新 FastCAS 密码
                <TextField
                  type="password"
                  autoComplete="new-password"
                  minLength={12}
                  required
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                />
              </label>
              <label>
                确认 FastCAS 新密码
                <TextField
                  type="password"
                  autoComplete="new-password"
                  required
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                />
              </label>
              {me.mfa_enabled && (
                <label>
                  改密动态验证码或恢复码
                  <TextField
                    autoComplete="one-time-code"
                    required
                    value={changeCode}
                    onChange={(e) => setChangeCode(e.target.value)}
                  />
                </label>
              )}
              <Button type="submit" variant="primary" disabled={busy}>
                <Icon icon={KeyRound} />
                {me.password_enabled
                  ? "修改 FastCAS 密码"
                  : "设置 FastCAS 密码"}
              </Button>
            </form>
          </section>
        </div>
        <div className="security-column">
          {(me.github_enabled || me.github_account) && (
            <section>
              <h2 className="icon-heading">
                <Icon icon={Link2} size={18} />
                GitHub 登录
              </h2>
              {me.github_account ? (
                <p>已绑定 GitHub：{me.github_account.login}</p>
              ) : (
                <>
                  <p>
                    绑定后可使用 GitHub 登录当前 FastCAS
                    账号。需要二次验证时，输入授权码即可继续。
                  </p>
                  <Button
                    disabled={busy}
                    onClick={() =>
                      void run(async () => {
                        const result = await api<{ authorization_url: string }>(
                          "/me/github",
                          {},
                        );
                        window.location.assign(result.authorization_url);
                      })
                    }
                  >
                    <Icon icon={Link2} />
                    绑定 GitHub
                  </Button>
                </>
              )}
            </section>
          )}
          <section>
            <h2 className="icon-heading">
              <Icon icon={ShieldCheck} size={18} />
              双重验证
            </h2>
            <p>使用认证器生成动态验证码。开启后请妥善保存一次性恢复码。</p>
            {me.mfa_enabled && (
              <>
                <p>更新恢复码时可能需要输入授权码；旧恢复码会立即失效。</p>
                <Button
                  disabled={busy}
                  onClick={async () => {
                    if (await confirm("生成新的恢复码并使所有旧恢复码失效？"))
                      void run(async () => {
                        const result = await api<{
                          recovery_codes: string[];
                        }>("/me/mfa/recovery-codes", {});
                        setRecovery(result.recovery_codes);
                        onNotice("恢复码已更新，旧码已失效");
                      });
                  }}
                >
                  <Icon icon={RefreshCw} />
                  更新恢复码
                </Button>
              </>
            )}
            {!me.mfa_enabled && !uri && (
              <Button
                disabled={busy}
                onClick={() =>
                  void run(async () =>
                    setUri(
                      (await api<{ otpauth_uri: string }>("/me/mfa/enroll", {}))
                        .otpauth_uri,
                    ),
                  )
                }
              >
                <Icon icon={Smartphone} />
                设置认证器
              </Button>
            )}
            {uri && (
              <>
                <p>
                  使用认证器扫描二维码，或手动导入下方 URI。此密钥只应由你保存。
                </p>
                <div className="authenticator-qr">
                  <QRCodeSVG
                    value={uri}
                    size={224}
                    marginSize={4}
                    title="认证器配置二维码"
                    role="img"
                    aria-label="认证器配置二维码"
                  />
                </div>
                <TextArea
                  className="secret-value"
                  aria-label="认证器配置"
                  readOnly
                  value={uri}
                />
                <label>
                  认证器动态验证码
                  <TextField
                    autoComplete="one-time-code"
                    inputMode="numeric"
                    value={enrollmentCode}
                    onChange={(e) => setEnrollmentCode(e.target.value)}
                  />
                </label>
                <Button
                  disabled={busy || !enrollmentCode}
                  onClick={() =>
                    void run(async () => {
                      const result = await api<{
                        recovery_codes: string[];
                      }>("/me/mfa/confirm", { code: enrollmentCode });
                      setRecovery(result.recovery_codes);
                      setUri("");
                      setEnrollmentCode("");
                      await refresh();
                    })
                  }
                >
                  <Icon icon={ShieldCheck} />
                  确认验证码并开启
                </Button>
              </>
            )}
            {recovery.length > 0 && (
              <>
                <p>请现在保存恢复码，离开页面后不再显示。</p>
                <pre className="secret-value">{recovery.join("\n")}</pre>
                <Button onClick={() => setRecovery([])}>
                  <Icon icon={EyeOff} />
                  已保存，隐藏恢复码
                </Button>
              </>
            )}
          </section>
        </div>
      </div>
      <section>
        <h2 className="icon-heading">
          <Icon icon={KeyRound} size={18} />
          登录密钥
        </h2>
        <p>
          每个账号绑定一个随机登录密钥（以 fck_ 开头）。在登录页展开“使用登录密钥登录”并粘贴密钥即可登录；FastCAS
          仅保存密钥的哈希，明文只在生成或重置时显示一次。
        </p>
        {me.login_key.bound ? (
          <p>
            当前密钥：<code>{me.login_key.hint}…</code>
            {me.login_key.created_at && (
              <> · 生成于 {new Date(me.login_key.created_at).toLocaleString()}</>
            )}
            {me.login_key.last_used_at && (
              <> · 最近使用 {new Date(me.login_key.last_used_at).toLocaleString()}</>
            )}
          </p>
        ) : (
          <p>当前未绑定登录密钥，可立即生成一个。</p>
        )}
        {issuedKey && (
          <>
            <Alert tone="success">
              新的登录密钥已生成，请立即保存。离开页面后不再显示。
            </Alert>
            <pre className="secret-value" aria-label="登录密钥">{issuedKey}</pre>
            <Button onClick={() => void copyKey(issuedKey)}>
              <Icon icon={Copy} />
              复制密钥
            </Button>
            <Button onClick={() => setIssuedKey("")}>
              <Icon icon={EyeOff} />
              已保存，隐藏密钥
            </Button>
          </>
        )}
        <Button
          variant="primary"
          disabled={busy}
          onClick={async () => {
            if (
              me.login_key.bound &&
              !(await confirm("确认重置登录密钥？旧密钥将立即失效。"))
            )
              return;
            void run(async () => {
              const result = await api<{ login_key: string }>(
                "/me/login-key/reset",
                {},
              );
              setIssuedKey(result.login_key);
              await refresh();
              onNotice(
                me.login_key.bound
                  ? "登录密钥已重置，旧密钥已失效"
                  : "登录密钥已生成",
              );
            });
          }}
        >
          <Icon icon={KeyRound} />
          {me.login_key.bound ? "重置登录密钥" : "生成登录密钥"}
        </Button>
        {me.login_key.bound && (
          <Button
            variant="danger"
            disabled={busy}
            onClick={async () => {
              if (
                await confirm("确认吊销登录密钥？吊销后将无法使用密钥登录，直到重新生成。")
              )
                void run(async () => {
                  await api("/me/login-key/revoke", {});
                  setIssuedKey("");
                  await refresh();
                  onNotice("登录密钥已吊销");
                });
            }}
          >
            <Icon icon={EyeOff} />
            吊销登录密钥
          </Button>
        )}
      </section>
    </>
  );
}
