# 维护与公开前检查

本页给出仓库内可复核的规则。托管平台的实时设置独立于分支文件，提交配置不会改变仓库可见性、权限或保护规则。

## 责任与复核

- [@LiangNing7](https://github.com/LiangNing7) 是当前 [CODEOWNERS](../.github/CODEOWNERS) 中的维护人，负责公开 API、依赖选择、私密报告协调和版本签署。
- 数据存储与租约、传输与注册、身份与授权需要独立审查者。备份维护人须同意承担职责并已具有写权限，之后在 CODEOWNERS 对应目录的同一行列出主备人员。该行会覆盖较早的通配匹配。当前没有第二位已确认的写入者。未完成增补前，应优先补齐独立审查能力，避免启用后让唯一所有者无法合并自己的变更。
- 报告人的身份与复现细节只交给处理人。行为争议由无利益冲突的组织所有者处理。见[行为准则](../CODE_OF_CONDUCT.md)和[安全报告](../SECURITY.md)。

## 主分支保护

[主分支规则模板](../.github/rulesets/main.json) 只针对 main。它要求至少一次独立批准、代码所有者评审、过期批准失效、最后推送获批、讨论解决、分支同步和七个检查通过，并禁止删除和强推。使用前先在测试 PR 核对检查的实际名称和来源。在仓库 Settings 的 Rulesets 页面导入 JSON，检查作用范围、所需评审与现有规则冲突，获得独立变更授权后才启用。模板没有预置绕过者。

[GitHub 规则集的可用范围](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets)取决于仓库可见性和方案。没有规则集权限时保持私有，保留评审与检查记录。不要为启用规则而擅自公开仓库。以下命令仅查看状态，无法读取时记录为未验证。

```bash
python3 -B scripts/policy.py
gh api repos/norastack/gobase/branches/main --jq .protected
gh api repos/norastack/gobase/rulesets
gh api repos/norastack/gobase/collaborators --jq '.[] | [.login, .role_name]'
gh api repos/norastack/gobase/private-vulnerability-reporting
gh api --include repos/norastack/gobase/vulnerability-alerts
```

## 公开前的人工确认

1. 维护人签认[包成熟度](stability.md)、已发布标签、许可证清单及变更说明。核对仓库历史与文档中的组织内部引用，清除不适合公开的内容。评审分支只使用合成示例。
2. 检查安全报告的收件渠道、私密告警、备份维护人和响应值班安排。用独立账户验证私密报告入口。模板、Dependabot 和定时任务在托管平台生效还依赖默认分支和相应权限。参照 [Dependabot 配置](https://docs.github.com/en/code-security/dependabot/working-with-dependabot/dependabot-options-reference)核查每周更新分组和安全告警。
3. 记录被审查的提交、分支保护和全部绿色检查。发布人使用自己的签名身份签署新标签，复核签名和来源清单。见[发布规则](release.md)。没有发布授权时只进行本地预演。
4. 如果组织以后单独批准公开，在无仓库凭据、无本地 replace 且全新缓存的独立机器上，按 [English quick start](../README.en.md) 安装已发布版本。验证匿名读权限和最小示例，再对外公告。私有阶段的文件代理测试无法替代此步骤。
