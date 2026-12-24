# MyGo 迁移前行为与截图基准

本基准保留 Branchline 在 MyGo v0.11.1 上的交互约定。对照 [设计规范](design.md) 和 [异步边界](architecture.md) 阅读。测试在 macOS 上使用临时 Git 仓库和 SSH 回环，远端推送用例只使用测试仓库。

## 需要保留的行为

下表列出 12 个专题的 39 个代表测试。场景对应 [截图目录](../internal/app/testdata/screenshots) 下的 `-light.png` 和 `-dark.png`。全部 74 个场景共 148 张基准图。

| 专题 | 操作与结果 | 代表测试 | 场景 |
| --- | --- | --- | --- |
| 架构与状态 | 回调回到原标签，写入未完成时不能替换会话 | `TestPostSitesClassified`、`TestRepoTabCommitBlocksReplacement` | activity-window |
| 仓库与标签 | 自动 Fetch 留在原标签，启动时只加载活动仓库，窄屏保留活动标签，移除有草稿的仓库可取消 | `TestRepoTabRestoreLoadsActiveOnly`、`TestRepoTabCompactStrip`、`TestRepoTabDuplicateTitles`、`TestRepoTabDraftSurvivesReplacement`、`TestRepoTabRemoveBackgroundDraft`、`TestAutoFetchSwitchRepoDuringFetch` | repo-tabs-compact、remove-draft |
| SSH 与认证 | 旧请求不能在新仓库提问，命令结束后收起提问，已输入的密码不进入下一个问题，取消后检查服务器引用 | `TestRepoTabLateQuestionAfterReplacement`、`TestRepoTabAskPassWaitsInOwningTab`、`TestRepoTabCloseCancelsAskPass`、`TestSyncAskPassClosesWithCommand`、`TestPassDialogDropsFinishedQuestions` | askpass-dialog |
| 工作区与提交 | 本机检查中保存、版本检查后的新编辑或暂存变化阻止原操作，保留提交说明。修改时间在未来的文件仍可丢弃 | `TestDiscardLaterEdit`、`TestDiscardLaterEditLoopbackSSH`、`TestLargeFileWarningRejectsNewIndex`、`TestDiscardEditDuringCheck`、`TestDiscardFutureFileTime` | changes-diff、large-files-warning |
| 历史与搜索 | 翻页时历史变化触发重读，旧搜索结果不能覆盖新结果 | `TestHistoryPagingHistoryChangedFallsBackToReload`、`TestCommitSearchRapidSearchesDiscardStaleResults` | history-detail、search-results |
| Diff 与 Blame | 快速换文件丢弃旧差异，取消后忽略后续归属数据 | `TestHistoryRapidFileSwitchDiscardsStaleDiff`、`TestFileBlameStreamCancelDiscardsLateBatches` | diff-hunk-bar、blame-view |
| 分支与同步 | 确认后目的地变化时，原地址与新增地址均不接收提交 | `TestPushDialogChangedDestination`、`TestPushDialogStaleLeaseError` | push-dialog |
| 合并和变基 | 来源、计划或冲突版本变化后拒绝沿用之前的确认 | `TestMergeGuardMergeTargetChanged`、`TestRebaseInteractiveGuardPlanChanged`、`TestConflictsStaleStateChangeProtections` | merge-dialog、merge-hunks-editor |
| 扩展操作 | PR 检出、子模块更新和命令执行检查目标，锁定的工作树拒绝删除 | `TestPullRequestsCheckOutGuards`、`TestSubmoduleUpdateConfirmStateChangedRefuses`、`TestCustomCommandChangedBeforeConfirm`、`TestWorktreeRemoveLockedRefused` | sidebar-pull-requests、custom-command-output |
| 设置 | 外部配置变化不覆盖，保存失败恢复选择 | `TestSettingsCommitGitExternalChangeRefusesOverwrite`、`TestSettingsAppearanceSaveFailureRevertsChoice` | settings-general、settings-git |
| 设计与键盘 | 换仓清空侧栏筛选，检查选中行对比度、危险操作 Enter 取消与 SSH 控件名称 | `TestHistorySelectedCommitRowContrast`、`TestDialogBatch6DiscardChangesEnterDoesNotDiscard`、`TestSettingsSSHKeysAccessibility`、`TestSidebarFilterClearAndRepoSwitch` | history-detail、settings-ssh-keys |
| 性能与打包 | 空闲帧不新增 Git 读，保持标签栏与历史行的分配预算，打包另跑脚本 | `TestFrameCostTabStrip`、`TestFrameCostHistorySelectedOne` | repo-tabs |

## 确认前后的检查

| 操作 | 记录时点 | 执行前复核 | 拒绝时的结果 |
| --- | --- | --- | --- |
| Discard | 打开弹窗后异步读取。检查结束前禁用确认 | 文件状态、重命名来源、工作树内容、索引模式和对象。另检查本机文件是否在弹窗打开后、检查结束前保存 | 校验失败时整批拒绝，重新查看后再发起 |
| 大文件警告 | 从同一次暂存差异读取文件并计算摘要 | 再读完整暂存差异，包括同名替换和新增文件 | 停止提交，保留说明 |
| Push 对话框 | 在仓库快照中保存每个远端所有实际推送地址的有序摘要 | 在写入前重新解析并核对地址，强推仍核对租约 | 无法核实或地址变化时停止，刷新后重新确认 |

SSH 使用远端首次读到的内容作为基准，不比较两台机器的时钟。最终检查和 Git 执行是分开的步骤，不能保证期间没有其他进程写入。测试分别在检查前后修改文件、索引和远端配置，检查拒绝结果并读回实际数据。

## 重跑

在仓库根目录执行。先比较迁移前后使用相同夹具的实际行为，再审查视觉差异。没有匹配到的测试、被跳过的场景和已删除的用例都要单独核对。

```sh
go build ./...
go tool mygo vet .
golangci-lint run ./...
env BRANCHLINE_REQUIRE_SSH=1 go test -count=1 ./internal/app -run '^Test(PostSitesClassified|RepoTabCommitBlocksReplacement|RepoTabRestoreLoadsActiveOnly|RepoTabCompactStrip|RepoTabDuplicateTitles|RepoTabDraftSurvivesReplacement|RepoTabRemoveBackgroundDraft|AutoFetchSwitchRepoDuringFetch|RepoTabLateQuestionAfterReplacement|RepoTabAskPassWaitsInOwningTab|RepoTabCloseCancelsAskPass|SyncAskPassClosesWithCommand|PassDialogDropsFinishedQuestions|DiscardLaterEdit|DiscardLaterEditLoopbackSSH|LargeFileWarningRejectsNewIndex|DiscardEditDuringCheck|DiscardFutureFileTime|HistoryPagingHistoryChangedFallsBackToReload|CommitSearchRapidSearchesDiscardStaleResults|HistoryRapidFileSwitchDiscardsStaleDiff|FileBlameStreamCancelDiscardsLateBatches|PushDialogChangedDestination|PushDialogStaleLeaseError|MergeGuardMergeTargetChanged|RebaseInteractiveGuardPlanChanged|ConflictsStaleStateChangeProtections|PullRequestsCheckOutGuards|SubmoduleUpdateConfirmStateChangedRefuses|CustomCommandChangedBeforeConfirm|WorktreeRemoveLockedRefused|SettingsCommitGitExternalChangeRefusesOverwrite|SettingsAppearanceSaveFailureRevertsChoice|HistorySelectedCommitRowContrast|DialogBatch6DiscardChangesEnterDoesNotDiscard|SettingsSSHKeysAccessibility|SidebarFilterClearAndRepoSwitch|FrameCostTabStrip|FrameCostHistorySelectedOne)$'
env BRANCHLINE_SCREENSHOT_STRICT=1 go test -count=1 ./internal/app -run '^Test(UIScreenshots|ScreenshotGoldenBudget)$'
sh scripts/package-macos_test.sh
sh scripts/release-zip_test.sh
```

完整回归分两次串行运行。团队工作区中同时存在测试槽脚本时，截图和完整回归都通过 `sh docs/pm/team/test-slot.sh` 包装，避免同机争用资源。

```sh
env BRANCHLINE_REQUIRE_SSH=1 python3 scripts/test-shards.py --shards 10
env BRANCHLINE_REQUIRE_SSH=1 python3 scripts/test-shards.py --race --shards 6
```

## 对照方法

1. 沿用 [截图环境记录](../internal/app/testdata/screenshots/meta.json) 与 [场景表](../internal/app/screenshot_test.go)。常规窗口为 1200 × 800 pt，比例 2。窄窗口场景使用 880 × 580 pt。区域截图只比较场景定义指定的区域。
2. 迁移开始时保存基准提交号。从该提交提取截图和环境记录，不在待比较版本上批量重写原图。保持固定文字、主题、窗口尺寸和动画时点。先确认场景状态和控件标签，再检查像素差异。原图、实图、差异图同时留存。
3. UI 迁移不能降低 Git 状态检查。核对工作树、索引、HEAD、目标引用和错误状态。特别复核正在写入时换仓、确认窗口打开后有外部变化、取消认证、后台完成和关闭标签。
4. 迁移后在同机复跑性能用例，比较每帧分配和 Git 命令数。保留非竞态和竞态全量的分开结果。截图不能替代真实窗口、键盘、读屏、远端主机和签名包冒烟。

## 迁移边界

启动、窗口、控件、渲染和测试器在应用层迁移。保持 session、repository、ops 和 Git 领域逻辑独立。先用单个对话框验证新旧 API 能否共存，再按窗口、共享控件、业务页、集成路径逐步迁移。只有实际完成对比的场景才能更新基准。
