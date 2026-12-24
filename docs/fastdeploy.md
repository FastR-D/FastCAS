# FastCAS 服务器部署

`.github/workflows/tag-ci.yml` 在 main、PR 和版本标签上验证并构建；只有推送 `v*` 标签会通过 FastDeploy 部署到 `fastrd`。普通提交的 commit message 包含 `v` 不会触发部署。手动运行验证 workflow 也不会直接部署。

普通运行参数直接写在该 workflow 的 `runtime-env`，使用字面 `KEY=value`，不要加 shell 引号。敏感值用该文件 `runtime-secrets` 中的同名仓库 Secrets，使用 `toJSON` 保留特殊字符。SSH 五项来自 FastR-D 组织的 `FASTRD_SSH_*` Secrets；请勿把凭证写入 YAML 或构建产物。

GitHub 登录需要额外设置仓库 Secrets：`FASTCAS_GITHUB_CLIENT_ID`、`FASTCAS_GITHUB_CLIENT_SECRET`。OAuth App 回调填写 `https://cas.fastrd.io/auth/github/callback`。workflow 已设置 `FASTCAS_GITHUB_REGISTRATION_ORG=FastR-D`，仅新 GitHub 注册检查正式组织成员资格，新账号默认管理员；已有账号绑定或登录保留原角色，管理接口仍要求 MFA。需先迁移数据库。详细配置与组织授权见 [GitHub 登录指南](github-login.md)。除此之外，用户也可以使用管理员签发的一次性凭证或通用邀请码注册，管理员通过 `bootstrap`（首个）或 `create-admin`（新增）创建。详见 [管理员与邀请注册](invitation-registration.md)。

构建 job 上传同一次运行的 `release.tar.gz` 和 `manifest.json`。FastDeploy 和打包器均固定到完整提交 `9a2c51dcd63f47a0e6c8f6bb07bd22ea589abbd2`，服务器不拉源码或重新安装依赖。代码相对路径由 [FastDeploy 应用配置](https://github.com/FastR-D/FastDeploy/blob/9a2c51dcd63f47a0e6c8f6bb07bd22ea589abbd2/config/apps.json) 注入，业务数据使用其中记录的原持久化路径。

发布示例（版本号每次必须唯一）：

```bash
git tag v2026.11.11.1
git push origin v2026.11.11.1
```

生产 Environment 仅允许 `v*` 标签和 main 上的手动回滚。切换后自动检查就绪，失败恢复旧代码和运行配置；数据库不会随代码回滚。需要回滚时，在 main 手动执行 `.github/workflows/rollback.yml`，输入部署日志中的准确当前 release ID；若当前版本已变化则拒绝执行。

适配 main 提交不会重启当前业务。首个生产标签仍需验证登录、集成功能及数据兼容性。完整运行时、共享目录、旧服务接管和检查限制见 [FastDeploy README](https://github.com/FastR-D/FastDeploy#readme)。
