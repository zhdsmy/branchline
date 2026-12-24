# Branchline 架构与异步边界

## 分层

| 层 | 位置 | 职责 |
| --- | --- | --- |
| 入口 | `main.go` | 仅调用 `app.Run()`，不含业务逻辑 |
| 应用壳与视图 | `internal/app` | 单窗口布局、路由、调色板、控件与各功能页；只读 UI 状态，不在绘制中执行 Git |
| 仓库会话 | `internal/session` | 持有一个打开的仓库的 `*git.Repo`（本机或 SSH）、快照、generation、按作用域取代的读取与统一写入口 |
| 快照编排 | `internal/repository` | 使用捕获的只读选项并发组装 `Snapshot`，不依赖窗口或 UI 状态 |
| 视图推导包 | `internal/changesview`、`internal/historyview`、`internal/refview`、`internal/diffview`、`internal/rebaseplan`、`internal/sliceid` | 从快照推导各页的行、树、缓存、计划与文案；不持有界面状态，不依赖 MyGo，也不碰 `app` |
| 写操作与活动 | `internal/ops`、`internal/activity` | 带守卫的写操作及其对话框的计划与校验、clone、补丁文件、askpass 接线；写操作的活动记录 |
| 纯逻辑包 | `internal/hosted`、`internal/deeplink`、`internal/customcmd`、`internal/repoerr`、`internal/issuelink`、`internal/diaglog` | 托管仓库网址、深链接解析、自定义命令规则、仓库错误归类、问题链接、诊断日志，不依赖 MyGo，也不碰 `app` |
| Git 与领域包 | `internal/git`、`internal/store`、`internal/sshkey`、`internal/sshconfig`、`internal/exttool`、`internal/update`、`internal/sshtest`、`internal/graphtest` 等 | Git 命令与本机/SSH 执行器、持久化与数据目录、SSH 密钥与配置、外部工具与编辑器、更新检查、测试底座，不依赖 MyGo 界面 |

`internal/app` 内部按模块分文件：`app.go`、`ui_main.go`、`ui_kit.go`、`ui_diff.go` 为共享壳层与协议；`ui_history.go`、`ui_changes.go`、`ui_refs.go`、`ui_repos.go`、`ui_sync.go` 分别承载各核心功能页并各自在文件内扩展其挂载在 `app` 上的页面状态。

不依赖界面、也不碰 `app` 的逻辑放进独立的包，单元测试跟着一起放；`internal/app` 只留界面、界面草稿状态、对话框文案和把它们接到会话上的代码。这些包不引用 `internal/app`，迁移 MyGo 大版本时可以在界面迁移完成前编译和测试。

功能的界面状态用 `featureState` 按类型挂在 `app` 上，不再新建包级的 `map[*app]` 表：条目永不删除会留下整个测试进程的状态，锁也掩盖了访问线程的问题。这些状态与 `app` 的其他字段一样只在 UI 线程读写，worker 不访问；新建功能的状态同样走 `featureState`，不改 `app.go`。

## 仓库标签

一个窗口可以开多个仓库标签（`internal/app/app_tabs.go`）。每个 `repoTab` 有自己的 `*session.Session` 和界面状态 `repoUIState`。活动标签的界面状态放在 `app` 的字段里；切换标签（`switchTab`）时整份换出、换入，不逐字段复制。

从界面请求打开仓库走 `requestOpenRepo`。已打开的仓库直接切换标签。当前标签有草稿或正在自动 Fetch 时，新仓库另开标签。其他写操作未完成时拒绝替换仓库。认证队列还要区分同一标签内的会话代次。换仓后旧队列关闭，已在等待和稍后到达的请求都收到取消。提问的命令结束后，它的问题随之撤回，迟到的回答不再送出。具体交互见 [界面与交互规范](design.md)，回归入口见 [迁移基准](migration-baseline.md)。

1. **状态归属**：属于一个仓库的状态用 `featureState`，每个标签一份，跟着标签换入换出。整个窗口共用一份的状态用 `appFeatureState`，例如设置、全局偏好、外部合并工具的结果、自动刷新的接线。新状态先定归属，再选函数。
2. **找标签**：
   - `currentTab()` 返回持有 `a.session` 的标签。在后台回调里，它是回调所属的标签，不一定是屏幕上的标签。
   - `inTab(tab, fn)` 在该标签的会话和界面状态下运行 `fn`；标签已关闭时不运行，返回 `false`。
   - `forEachSession(fn)` 只遍历每个标签的会话，不换界面状态。用于要马上到达所有标签的窗口级变化，例如改了 Git 设置后重建执行器。
3. **完成回调回到发起标签**：仓库相关的后台操作，在 UI 线程启动 worker 之前调用 `postInTab()` 取得投递函数。完成回调在发起标签里运行：用户切到别的标签后，它照样改发起标签；标签关闭后，回调被丢弃。只有窗口级的完成才直接用 `a.post`。要打开仓库的流程用 `openRepoFrom(origin, meta)`：用户已经切到别的标签时，不抢屏幕上的标签，只出 toast。
4. **守卫**：`TestPostSitesClassified`（`internal/app/app_post_sites_test.go`）扫描源码里每个 `a.post` 和 `postInTab` 调用点，按表归为 window、tab 或 infra，每行写理由。新调用点没登记，或者 window 回调碰到标签状态，测试就失败。

## 后台操作约束

1. **UI 线程捕获参数**：启动后台读或写前，必须在 UI 线程捕获 `*git.Repo`、`repository.Options`、提交信息、路径和目标引用。worker 不读取 `app`、`session.Session`、对话框草稿或 `store` 的可变字段。
2. **结果回到 UI 线程**：慢 I/O 与 Git 命令均在后台执行，结果通过 `Window.Update`（`app.post`）排队回到 UI 线程。`post` 是异步入队，不是同步调用；禁止在 `post` 闭包写入后于后台线程立即读取返回值。
3. **generation 丢弃过期结果**：
   - `repoGen` 在每次切换或关闭仓库时递增；旧仓库的快照读、写完成或局部读回到 UI 线程时必须直接丢弃，不得改写新仓库的快照、loading、busy 或错误。
   - `loadGen` 在每次重读或开始写操作时递增；被取代的旧读取不得覆盖新快照，也不得清除新请求的 loading 或错误。
   - 局部异步读（如提交详情、文件 diff）走 `session.Read`，同时校验 `repoGen` 与作用域序号。
4. **统一写入口**：修改仓库状态的 Git 操作统一经 `Session.Do` / `DoThen` 执行：
   - 设置忙状态并拒绝重入（忙时返回 `false`，不启动第二个 worker）；
   - 开始前推进 `loadGen`，避免写前旧读覆盖写后状态；
   - 完成回到 UI 线程且 `repoGen` 仍一致时清除忙状态，无论成功或失败均安排重读快照，并将写错误保留在独立的 `actionErr`（不与快照加载错误 `loadErr` 互相覆盖）；
   - `DoThen` 的 `after` 回调在安排重读之后执行，不得假设重读已完成。
5. **不因绘制触发请求**：视图单次事件可能重建多次，禁止在 `view` 中无条件发起 Git 或网络请求；失败状态保留至用户显式重试或切换仓库。
6. **MyGo 生命周期**：不保存 `*ui.Context`、`ui.Element` 或部件值到状态或 goroutine；使用 `c.Key(...)` 与 `ui.Handle` 保持控件身份，由 `go tool mygo vet .` 守护。
7. **确定性测试调度**：界面测试使用 `internal/app/helpers_test.go` 的 `uiQueue` 显式排空 worker 回调，并用 `PauseWorkers` 控制并发顺序，不用 `time.Sleep` 轮询，也不用 `go fn()` 代替生产调度。
8. **应用自己不执行仓库配置的程序**：仓库可能来自别人，它的 `.git/config` 能指定要执行的程序。用户的操作（点开提交、暂存、Fetch 等）和 git 命令行一样，照常执行它们。应用自己发起的动作（打开、切换、自动刷新、写后重读、翻页、自动 Fetch）不能替用户执行它们：
   - 状态读取先用 `passiveFilterConfig` 关掉仓库自己定义的过滤器。仓库给 Git LFS 加了扩展时，`lfs` 过滤器也算仓库自己的。
   - 自动读取都在 `Repo.WithoutTransports()` 上执行，Git 不会为了补下载缺失的对象去连接远端。`repository.Load` 和 `Poll` 已经内置；别处新增自动读取时要自己加。
   - 自动 Fetch 一定要用仓库的配置连接远端，所以只重复用户做过的事：新加进列表的仓库带 `AwaitFetch` 标记，用户在那里 Fetch 或 Pull 过一次才清掉。应用自己克隆的仓库不用等，工作树沿用原仓库的标记。
9. **同一条 SSH 连接上的命令数有上限**：同一台服务器的仓库共用一条连接。`SSHExecutor.Run` 同时最多执行 `maxSessions`（8）条 Git 命令，其余排队，因为 sshd 默认只允许 10 个会话（`MaxSessions`），超出的会被拒绝。密码应答和取消命令不排队，否则占着位置等密码或等取消的命令会互相卡住。

## MyGo 可访问性与测试已知坑

以下行为已在当前依赖的上游 `github.com/egoist/mygo v0.10.0` 源码中确认，编写界面与 `ui.Tester` 测试时必须遵守（升级 mygo 版本时复核）：

1. **裸 `ui.Row` 不会把 `AccessSelected` 映射成 `Tester` 的 `Selected`**：
   - 原因：裸 `ui.Row` 的默认可访问性角色是 `RoleGroup`（`ui/access.go:616-619`）；`AccessSelected` 底层走的是 `Checked`（`ui/access.go:460`），而 `ui.Tester` 仅在 `RoleTab`、`RoleTreeItem`、`RoleRow`、`RoleListItem`、`RoleCell`、`RoleColumnHeader`、`RoleRowHeader` 这 7 种角色上才把 `Checked` 映射成 `AccessInfo.Selected`（`ui/tester_access.go:239-243`）。
   - 正确写法：自定义可选列表行必须显式设置 `Role(ui.RoleListItem)`（或其他上述受支持的角色）：
     ```go
     ui.Row(c.Key(id)).Role(ui.RoleListItem).AccessSelected(selected)
     ```
2. **`.Label()` 非空时会替换节点原文本，改变 `Tester` 匹配目标**：
   - 原因：元素的 `.Label()` 非空时，运行时用 `label` 替换其自身的 `e.text` 写入 `rt.labels` 并进入可访问性树（`ui/runtime.go:1815-1825`）；此后 `ui.Tester` 的 `Find`、`Texts`、`HasText`、`Click` 全部按该 `label` 匹配，不再按元素的原显示文本匹配。
   - 正确写法：需要为列表行或按钮指定唯一可访问性标签时，把 `.Label(...)` 加在外层交互容器上，保留内层需要被文本断言的 `ui.Text` 不设 `.Label()`（测试中点击该容器时按显式 `Label` 定位）：
     ```go
     ui.Row(c.Key(id)).Role(ui.RoleListItem).Label("Commit " + shortHash).Children(func() { ui.Text(c, subject) })
     ```
