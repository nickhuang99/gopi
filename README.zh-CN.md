<!-- doc-class: normative -->

<div align="center">

# gopi

**一个静态二进制里的编程 agent —— 而且上下文用尽时它不会把活丢掉。**

你的编程 agent 一压缩上下文，就把正在做的事忘了。gopi 把工作立成**账本里的一行**，
交给一个 worker 在它自己的 git clone 里跑，事后把教训记住。没有 Node、没有 Python、
没有 Docker、没有 `node_modules`。

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go 1.24+](https://img.shields.io/badge/go-1.24%2B-00ADD8.svg)](https://go.dev/dl/)
[![No CGO](https://img.shields.io/badge/cgo-disabled-success.svg)](#边界)

<img src="docs/hero.png" alt="gopi chat —— 真实运行截图，一启动就是这张界面" width="1292">

**三条命令到第一个回答**（只需一个 API key；下面的 `gopi`：从源码构建又没 `make install` 的话就是 `./bin/gopi`）：

```bash
curl -fsSL https://raw.githubusercontent.com/nickhuang99/gopi/master/install.sh | sh
gopi config setup                # 生成 ~/.gopi/settings.json（模板）+ 账本
$EDITOR ~/.gopi/settings.json    # 把 DeepSeek API key 填进 "api_key"，然后 gopi chat
```

去 <https://platform.deepseek.com/> → **API keys** → **Create API key** 拿 key（创建后立刻复制 ——
完整 key 只显示一次）。真 key 绝不要写进会提交的文件。不想改文件就在 shell 里导出
`ANTHROPIC_AUTH_TOKEN='sk-...'` 和 `ANTHROPIC_BASE_URL='https://api.deepseek.com/anthropic'`（环境变量优先）。
预编译包、从源码安装的完整说明：[INSTALL.md](INSTALL.md)。

[English](README.md) · 简体中文 · [安装](INSTALL.md) · [命令](COMMANDS.md) · [**在线演示（静态，无需 key）**](https://nickhuang99.github.io/gopi/demo/ledger-walkthrough/) · [配置(raw)](https://raw.githubusercontent.com/nickhuang99/gopi/master/CONFIG.md)

</div>

![四帧：构建它、读账本、交一个任务、让 worker 在独立 clone 里跑完](docs/quickstart.gif)

*上面每一帧都是一个真实命令的真实输出 —— 由 `gopi tool text2img` 渲染成 PNG、
由 `gopi tool gif` 拼成 GIF。两个都是这个二进制自己。整条链没有 ffmpeg、没有
ImageMagick（[复现配方](docs/quickstart.md)）。*

**为什么是账本，不是一段对话？** 对话窗口一压缩上下文，就把这件事忘了。gopi 把工作立成账本里
带状态机的一行，给每个 worker 一个自己的 clone，自合并交付，事后把经验蒸馏进记忆供下次运行召回 ——
于是一个人能同时盯住多个 agent，不用重新解释任务。诚实边界见[§ 边界](#边界)；全部命令见 [COMMANDS.md](COMMANDS.md)。

**默认全放权。** 大多数编程 agent 每一步都要停下来问 —— 这个改动批不批准、这条命令跑不跑。
gopi 反过来：一个会话执行命令、改文件、提交、推送，都不请示。仍然必须由人决定的只有三类，而且刻意写得很窄：
不可逆的 git ref 移动、对不属于自己的进程发信号、破坏性系统操作。

*Harness*（智能体运行框架）这个词很多人不认识，所以放在第一句。市面上大多数"AI 应用"**不是** harness：
它们是跑在 harness 之上的应用。gopi 是 harness 本体 —— 一个完整的编程 agent（对话、文件工具、记忆、可续跑的
会话）**外加**只有 harness 才需要的那套机制：工作账本、派发、每个 worker 一个独立 clone、自合并交付。

多个 agent 也可以同时做同一件事：**任何会话都能给任何别的会话发消息**，同机或跨机，而且每个都能拒绝对方的证据。

## 它长什么样

不是示意图：下面每一块都是这个二进制的**真实屏幕抓取**，跑在真实 X 服务器上，由
`gopi tool capture`（X11 `GetImage`）直接从帧缓冲读出来，或者由 `gopi tool shot` 用
DevTools 协议驱动 headless Chromium 拍下来。没有一张是重画的、重打的或加了标注的。

![gopi chat --tools：终端里的 you> 提示、模型思考过程与回答](docs/images/chat-tui.png)

**`gopi chat --tools`** —— 终端里的交互式 agent。答案流式输出，末尾再打一段
`[IMPORTANT]` 自记录，说明这一轮谈了什么；下一轮（或过几天再开的会话）继承这段摘要，
而不是重读整份流水。

![gopi web：浏览器里的聊天界面，同一条对话里有提问也有回答](docs/images/web-ui.png)

**`gopi web`** —— 同一个 agent 搬进浏览器：纯 Go + SSE，一个页面、一次长连接的
`/api/chat` 回合，答案逐 token 流出来。链上没有 Node，而且历史由服务器持有，刷新页面
不会丢对话。

![gopi task list：一行行任务，带状态、标签与时间](docs/images/task-ledger.png)

**`gopi task list`** —— 工作单位是账本里的**一行**，不是一段对话：一个 id、一个状态、
标签、谁提交的、什么时候。它比创建它的那个会话活得久，之后由某个 worker 认领去跑。

![gopi worker --status：每个在跑的 worker 各自持有的任务](docs/images/worker-status.png)

**`gopi worker --status`** —— 每个在跑的 worker 连同**它持有的 task id** 一起列出来，
所以「谁在跑哪件活」是一个测量值，不是猜的。

---

## 证据：这个项目是一个 agent 自己写的

这一页其余部分都是论断；这一段是托住所有论断的东西。

**这个仓库几乎每一行都是 gopi 自己写的。** 它的发起人不写 Go —— 他把工作立成账本里
的行，读回结果，掌握方向。代码由 worker 交上来：每个 worker 在自己的 clone 里跑，
自己合并。这不是杂技，这是唯一诚实的办法：证明上面说的那套委派，在一个真实的代码库上
扛得住。

```bash
git ls-files '*.go' | xargs wc -l | tail -1     # 这个仓库，今天
```

`scripts/gopi-stats.sh` 把其余的量出来，实时、直接读 git 对象库 —— 下面没有一个硬编码数字。
在完整的研发仓里（这个发布仓是它的一个筛选子集）：

```
1,196 个生产文件 · 532,870 行 · 13,161 个函数 · 100 个包
2,571 个测试文件 · 746,839 行测试 · 测试:生产 比值 1.40
2,989 个 markdown 文件 · 587,918 行文档
```

最后那个比值值得多看一眼：**测试代码比生产代码还多 40%**。检查 agent 的活的是测试，
不是一个人逐行读 diff。一个不读 Go 的发起人无法用眼睛审 50 万行，所以测试套件就是
审稿人，它必须是更大的那一半。

---

## 它和别的 agent 哪里不一样

大多数 agent harness 回答的是「怎么跟一个会改文件的模型聊天」。
gopi 回答的是另一个问题：**一个人怎么在没有雇员的情况下运营一家软件公司。**
问题不一样，核心对象就不一样。

### 1. 工作单位是账本里的一行，不是一段对话

主流 agent 里，你说完、上下文压缩、这件事就不留痕迹了。在 gopi 里，一件工作是一**行**：
有 id、有状态机、有认领人、有交付分支、有一个几个月后还能翻出来读的会话目录。

```bash
$ gopi task submit "把 config 加载路径从相对改成绝对" --tags refactor
Task queued: 01a201ec-3cbc-7af2-ace5-e554fbb102dc (status=pending, source=agent, tags=refactor)
```

这一行能挺过崩溃、重启和 `rm -rf ~/.gopi`。事后可以问它任何事：

```bash
gopi task show 01a201ec-3cbc-7af2-ace5-e554fbb102dc   # 状态、认领人、父行、payload 修订史、交付证据
gopi task list --status pending                        # 什么能被认领，以及某行为什么被挡住
```

**失败不是终点。** `gopi worker --resume <id>` 在同一行、同一目录里接着跑，checkpoint 追加；
`gopi task clone <id>` 给一个干净房间，从头重做。该用哪个由 `gopi task status <id>` 的**退出码**
决定，不由你对当时情况的记忆决定。

### 2. worker 在自己的 clone 里跑，自己合并

整个系统存在的意义是：**持有上下文的那个不是你。**
`gopi worker` 认领一行、把仓库 clone 到私有目录、干活、构建、拉集成分支、
**自己解决冲突**、推送。然后这一行带着证据。

```bash
$ gopi worker 01a201ec-3cbc-7af2-ace5-e554fbb102dc
# ...在隔离环境里跑完...
clone-channel: attempt 1/M: push accepted
```

交不出去的运行会点名说清楚（`clone channel: delivery did not land — …`），**不会沉默**。

### 3. 记忆是一个子系统，不是外挂一个向量库

三层，全部可查、可搜、可投票：

| 层 | 装什么 | 怎么问 |
|---|---|---|
| 蒸馏 | 一行一条可复用经验：主题 / 问题 / 答案 / 关键词 | `gopi memory search "为什么 build 会红"` |
| 流程 | 可复用工作流，按步骤排列 | `gopi memory search "<任务>"` |
| 会话索引 | 过去每一次运行的每一轮，各一条可搜笔记 | `gopi session notes "<query>"` |

检索是**自动的** —— 相关的经验在你问之前就被预取进提示词。
反馈会推动置信度，所以差的沉下去、好的浮上来。

### 4. 多个 agent 能一起做同一件事，而且能互相纠正

如果只能留一条，我们留这条。Claude Code 也有这个能力，而且能跨机器；对我们真正要紧的差别在 peer 是什么 ——
在那边它是同一个用户的另一个会话，在这里 peer **是账本行上的一个 dispatched worker**，一条消息可以改变已经跑起来的工作。

一个 gopi 会话可以给**另一个 agent 的会话**发消息，同机或跨机，一次工具调用或一条命令：

```bash
$ gopi notify --session <另一个会话的 id> --message "$(cat findings.md)"
delivered: 1 message into .../messages/inbox.jsonl
```

消息落进对方自己的收件箱，在它的**下一个回合边界**被取走：正在跑的一轮不会被打断，
空闲的会话会自己醒来读。收方可以用同一条命令回信，于是两个 agent 之间直接对话，
不需要经过你。

```bash
gopi notify --peer hp --session <id> --message "..."   # 跨主机，走已声明的 ssh 腿
```

**它不是聊天室。** 每个会话有自己的任务清单、自己的账本行、自己的 git ground。
过线的是**证据** —— 一条命令和它的输出 —— 而收方**有权不认**。这正是重点：
第二双眼睛能说出"你这个测量支撑不了你的结论"。

**实际长什么样。** 在这个项目的一次协作里，两个 agent 在同一份账本上工作了一天，
反复推翻对方：

- 一个报"还有 3 行是旧的分词格式"。另一个把原始行拉出来，证明产生 `3` 的那个判据本身是错的
  —— 正确答案是 **0 行**。前一个结论被撤回。
- 一个立 bug 说"控制台把绝对路径写死了"。另一个证明那串绝对路径来自**报告者自己 echo 里的
  `bash` 波浪号展开**，不是程序输出 —— 源码里那一行用的是 `~`。那条 bug 被作为误报取消。
- 一个判定"2002 行的交付物从没被提交过"。另一个逐文件比对 blob，发现内容**已经落库**，
  只是换了提交哈希（交付通道会 rebase，哈希被重写是设计行为）。结论从"工作丢了"翻成"工作已落地"。

那一天两边都错过，也都在对方错的地方对过。**单个 agent 做不到这件事**：
它自己的上下文里没有任何东西会反对它。

**诚实的边界。** 投递是即时的；**被读到取决于收方走到回合边界**，可能要几分钟。
一个已经卡在循环里的 agent 永远读不到收件箱 —— 这套机制是给正在工作的 agent 补信息，
**不能让一个坏掉的 agent 复活**。跨主机投递需要已声明的 peer 和一条通的 ssh 腿，
缺任何一样都会带原因地报错。

完整例子见 [`examples/session-collaboration/`](examples/session-collaboration/)。

### 5. 它能看屏幕、也能操作屏幕

这不是外挂一个截图工具：是手写的 X11 协议客户端，纯 Go，零 CGO。
捕获 → 读 → 操作 → 验证，每一步都有像素哈希证明它真的变了。

```bash
gopi tool capture --self                    # gopi 自己所在的那个终端，按 pid 解析，不会抓错窗口
gopi tool vision_analyze shot.png   # 这张屏幕说了什么？
gopi tool act move 640 400                  # 操作真实桌面
```

---

## 看它怎么跑

**看几段真实会话（各约 14 分钟，其中一段约 1.5 分钟）。** 一位操作员、一行派发出去的任务账、以及在各自
clone 里跑完再回报的 worker —— 完整闭环，不是摆拍。这是看懂真实使用场景最快的路径：

- [▶ 中文讲解 —— 派活给 worker 并盯它跑完](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-07.mp4) —— 先讨论取消 chat UI 的黑名单白名单护栏、让 agent 不受限制，再查看正在跑的任务（一个找 GCC bug、已跑 11 小时的 agent）。检查 9000 多张《英雄无敌 3》地图的翻译，坚持把损坏地图剔除，否则游戏一加载就死机。最后展示三种 replay：session replay（逐 turn 看思考、上下文和工具调用）、chat replay（忠实重演、还原当时的缓存命中率）、screen replay（录制原始屏幕字节流，用于 debug）。
  - **小体积版（540p，约 1/4 大小）**：[▶ 观看](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-07-small.mp4)
- [▶ 英文讲解 —— 一版标注好的演示](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-08-en.mp4) —— 讲解为研究长会话而做的三种 replay。session replay 里讲解者用翻页键在一段 58 turn（还有一段 372 turn）的日志里逐轮翻看，展示每一轮的思考、上下文、工具调用和结尾的 important notes 摘要；chat replay 从原始日志忠实重演整个会话，还原当时的上下传 token 数和缓存命中率；screen replay 是最原始的一种，直接录制当时的屏幕字节流，可用于 debug。
  - **小体积版（540p，约 1/4 大小）**：[▶ 观看](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-08-en-small.mp4)
- [▶ 中文讲解 —— 两个 chat agent 协同做工作流](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-zh.mp4) —— 操作员用语音和一个 chat agent 对话，查《英雄无敌 3》地图翻译进展。agent 发现有失败的任务（一个已修好的 git repo 限制），确认全量翻译完成、把地图装回游戏实测可用，并提 bug、改任务状态。讲解者还展示了一个 360 turn 会话的上下文窗口与缓存命中率，说明两台电脑如何把代码推到同一服务器协同、以及 worker 如何在重编译的新 binary 上 resume 会话——一个自我 bootstrap 的闭环。
  - **小体积版（540p，约 1/4 大小）**：[▶ 观看](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-zh-small.mp4)
- [▶ 中文讲解 —— 用 KPI 方式管理一个 agent 团队（1.5 分钟）](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-boling5-zh.mp4) —— 短片提出「像公司一样运作 agent」的想法：一个主 agent 收集四个 agent 每天的工作计划、进展和困难，写工作日志，第二天再和前一天的日志比对。这是 agent 团队管理的探索，不是已完成的功能。
  - **小体积版（540p，约 1/4 大小）**：[▶ 观看](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-09-boling5-zh-small.mp4)
- [▶ 中文讲解 —— 用 KPI 方式管理三个 agent（8.4 分钟）](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-11-boling5-zh.mp4) —— 实况演示今天的 KPI 制度：一个 PM agent 管理另外三个 agent（地图线、视频线、C++ 线），逐一介绍各条线的工作流程与当前状态——派活、盯 worker 跑、查进展和困难——是多 agent 协作的真实工作状况介绍，不是摆拍。
- [▶ 英文讲解 —— Web GUI 演示，以及一个跑了 11 天的服务（13.5 分钟）](https://www.staroceans.com/screen-recording/gopi-demo-2026-12-11-en-webgui.mp4) —— 一次没有彩排的 Web GUI 演示：讲解者录到一半忘了语法，排查时意外发现这个 web server 已经连续运行 11 天 15 小时。全局只有一个实例，由 `~/.gopi/web-server/run.lock`（记录 pid、内核 startticks 与获取时间）保证互斥，因此固定的 8899 端口给所有人看到的是同一个共享会话。全片保留、包括试错过程——这份真实正是它的价值所在。
- [▶ 中文讲解 —— 核实 agent 找到的 C++「bug」是不是真的（3.8 分钟）](https://www.staroceans.com/screen-recording/gopi-boling-7-2026-12-15-zh.mp4) —— 操作员质疑一个做 C++ 研究的 agent 声称找到的 bug：这个 bug 到底是不是真的，编译器压根没支持这个 feature 时去测它是不是瞎胡闹？他讲解光看编译器版本不够，得查 GCC 官方的 feature 支持表（就像 godbolt/Compiler Explorer 那样），并举了一个连 WG21 都还没说支持的 feature 为例。这个 agent 在本地重新编译了 14、15 个 GCC/Clang 版本，做了一个「官方编译器矩阵查询」页面，可以选编译器和 C++ 标准在线编译运行，模板函数的例子在 GCC 14 / C++17 下报错。操作员很满意——agent 大概 10 分钟就做了出来，「AI 很强大」。
  - **小体积版（540p，约 1/3 大小）**：[▶ 观看](https://www.staroceans.com/screen-recording/gopi-boling-7-2026-12-15-zh-small.mp4)

讲解覆盖了派活、盯 worker 跑、查记忆、以及核实到底发生了什么。下面十三个文字例子是同样
的机制，只是逐帧定格下来。

**13 个实跑例子** —— `ls -d examples/*/ | wc -l` 就是那个数，每个目录都收录在
[`examples/README.md`](examples/README.md)。本页链到全部十三个；每一个都来自**真实运行**，
输出是原文，不是示意图。

<table>
<tr>
<td width="50%"><img src="examples/workflow-dispatch/demo.gif" alt="派发任务"></td>
<td width="50%"><img src="examples/parallel-projects/demo.gif" alt="并行项目"></td>
</tr>
<tr>
<td><b>提交一行，让 worker 去跑</b><br><code>submit</code> → 一个 clone → 一个 worker → 提交回来。<a href="examples/workflow-dispatch/">完整走一遍</a></td>
<td><b>同时做几个项目</b><br>互不相干的行，各自在自己的 clone 里，没有共享工作目录。<a href="examples/parallel-projects/">完整走一遍</a></td>
</tr>
<tr>
<td><img src="examples/session-collaboration/replay.gif" alt="两个 agent 互相纠正"></td>
<td><img src="examples/self-development/demo.gif" alt="自我开发"></td>
</tr>
<tr>
<td><b>两个 agent 互相纠正</b><br>一次真实的收件箱往来——一个 agent 推翻了另一个的结论。<a href="examples/session-collaboration/">完整走一遍</a></td>
<td><b>gopi 开发 gopi</b><br>这个仓库就是它自己的 worker 在自己的账本上写出来的。<a href="examples/self-development/">完整走一遍</a></td>
</tr>
<tr>
<td><img src="examples/agent-collaboration/agent-collaboration.gif" alt="为什么两个 agent 胜过一个"></td>
<td><img src="examples/task-and-git/task-and-git.gif" alt="同一行的 git 视角"></td>
</tr>
<tr>
<td><b>为什么两个 agent 胜过一个更聪明的</b><br><code>delivered</code> 回执是读的人写的；三次纠正里有两次是作者错了。<a href="examples/agent-collaboration/">完整走一遍</a></td>
<td><b>同一行，从 git 那边看</b><br>一个 worker 的 clone 在运行中长什么样，以及为什么跑的人从不自己 push。<a href="examples/task-and-git/">完整走一遍</a></td>
</tr>
</table>

另外七个，各讲一个机制：

- **[记忆的出处](examples/memory-provenance/)** —— 每条命中都带着它从哪来（`sess=… round=…`），而一条没人投票的注入记忆会被剪掉：162 次注入里只有 14 次拿到过票。
- **[agent 协作](examples/agent-collaboration/)** —— 邮箱这层的契约，以及两个 agent 三次互相推翻对方的经过。
- **[会话回放](examples/session-replay/)** —— 把跑完的会话原样流回来，一个字节不差，不碰模型。
- **[Token 与缓存](examples/token-and-cache/)** —— 一次运行花了多少，以及为什么这个数不是估算。
- **[失败后接着跑](examples/resume-after-failure/)** —— 一次失败判的是"这一次尝试"，不是"这件活"。
- **[语音输入](examples/voice-input/)** —— 四个引擎一个命令；真实数字，包括不好看的那些。
- **[不信「完成了」](examples/worker-false-completion/)** —— 状态是这一轮自己说的话，不是测量；三种「做完了」其实没做完。
- **[gopi chat 实操](examples/chat-in-action/)** —— 一次交互式会话，四帧：发出去之前的输入、这一轮真正在跑的时候，以及说明那些数字到底指什么的状态栏。
- **[同一行，从 git 那边看](examples/task-and-git/)** —— 运行中的 worker clone：一行、一个 clone、一个分支，push 的是 END hook 而不是这个 run 自己。

---

## 用 gopi 做出来的项目

下面这些项目都是 gopi 的 worker 做出来的：每件事记为账本一行，worker 在自己的 clone 里跑完并自合并。它们就是「这个工具能做出什么」的实际回答；数字均取自链接来源的实测值。

| 项目 | 简介 | 链接 |
|---|---|---|
| homm3-maps | 《英雄无敌 3》中文地图库 —— 8451 张整理地图（8178 张 `.h3m` + 273 个 `.h3c`） | [GitHub](https://github.com/nickhuang99/homm3-maps) |
| h3m-tools | HoMM3 地图翻译与修复工具链（`roe-i18n`） | [GitHub](https://github.com/nickhuang99/h3m-tools) |
| h3mtxt-fork | 支持 UTF-8 / RoE 的 `.h3m` ↔ JSON 工具 fork | [GitHub](https://github.com/nickhuang99/h3mtxt-fork) |
| homm3-kb | HoMM3 离线维基知识库 —— 3367 页 | [在线](https://www.staroceans.com/homm3-kb/index.html) |
| traffic | 厦门公交模拟 POC —— 521 条线路多车动画 + 挑战评分 | [在线](https://www.staroceans.com/traffic/) |
| rail | 高铁运行模拟 POC —— 45 条线路、2390 趟列车、987 站 | [在线](https://www.staroceans.com/rail/) |
| cxx-hunt | C++ 编译器缺陷猎取、判定与最小复现（含 cppreference 例子工作；完整例子索引见该仓 README） | [GitHub](https://github.com/nickhuang99/cxx-hunt) |
| poems | 诗歌朗诵动画与文本档案 | [在线](https://www.staroceans.com/poem/) |
| thermals | 只读热状态工具 | [GitHub](https://github.com/nickhuang99/thermals) |

---

## gopi 与其他主流 harness

| | gopi | Crush | Claude Code | Pi | Codex CLI |
|---|---|---|---|---|---|
| **运行时依赖** | 无（静态二进制） | Go 二进制 | Node.js 18+ | Node.js 22.19+ | 见其 README |
| **工作单位** | 账本行，跨会话存活 | 会话 | 会话 | 会话 | 会话 |
| **上下文压缩后工作还在吗** | 在 —— 它就是一条数据库记录 | 不在 | 不在 | 不在 | 不在 |
| **无人值守派发** | `gopi worker` 认领并跑完 | README 未提及 | README 未提及 | print/JSON 模式 | README 未提及 |
| **agent 之间通信** | 任何会话都能给任何别的会话发消息，同机或跨机；收方在下一个回合边界取走，且可以拒绝发送方的证据 | 仅单向 —— MCP **Channels** 把事件**推进**会话，没有会话寻址另一个会话 | 有 —— **cross-session messaging**（`ListAgents` / `SendMessage`，需 v2.1.224+，含跨机器）与 **agent teams**（实验性）；peer 的消息被当作输入而非权威 | 无 —— 它自己的 README：「skips features like sub-agents」 | 仅 subagent —— 父 agent 并行派生、子 agent 把摘要回给主线程 |
| **每个任务的隔离** | 独立 git clone，自动回收 | README 未提及 | README 未提及 | README 未提及 | sandbox |
| **长期记忆** | 三层 + FTS + 反馈 + 自动预取 | README 未提及 | README 未提及 | README 未提及 | README 未提及 |
| **桌面控制** | 纯 Go X11，无依赖 | README 未提及 | README 未提及 | README 未提及 | README 未提及 |
| **多模型** | DeepSeek（自带 key），Anthropic/OpenAI 兼容经 proxy | 多家 | Anthropic | 多家 | OpenAI |

<sub>agent 通信这一行是**实测**的，不是从各家的 README 里读出来的（2026-11-24 核查，来源点名）：
Claude Code —— [code.claude.com/docs/en/cross-session-messaging](https://code.claude.com/docs/en/cross-session-messaging)
与 [code.claude.com/docs/en/agent-teams](https://code.claude.com/docs/en/agent-teams)（它自己的 README 一个字没提）；
Codex —— [developers.openai.com/codex/subagents](https://developers.openai.com/codex/subagents)；
Crush —— 其 README 的 Channels 一节；Pi —— 其 README。
这一行**不**声称 gopi 的机制更好：Claude Code 能到达别的会话**也能跨机器**，且把 peer 的消息当输入而非权威 ——
这条边界 gopi 没有划。gopi 在这里声称的更窄、也可检验：peer 可以是**账本行上的 dispatched worker**、
消息在收方**未运行**时仍然 durable、发送方的证据**可以被拒绝并重新推导**而不是照办。</sub>

<sub>「README 未提及」就是这个意思：本表写作时，那个字符串没有出现在该项目自己的 README 里。
它**不是**「对方没有这个能力」的断言 —— 其中大多数通过插件能做到更多。请把每一行读成
「各家选择宣传什么」，绝不要当成功能审计。数字与引文均取自各项目自己的 README，
依赖本表之前请自行复核。</sub>

**gopi 弱在哪里，诚实写出来：** 没有 MCP、只有 Linux 发布包（macOS 能交叉编译但没真跑过；
Windows 走 WSL，没有原生 `gopi.exe`）、开箱只有一家模型、没有 npm/brew 包。见[§ 边界](#边界)。

---

## 安装

**预编译（不需要工具链，脚本自己校验 sha256）：**

```bash
curl -fsSL https://raw.githubusercontent.com/nickhuang99/gopi/master/install.sh | sh
```

**或者从源码**（Go 1.24.0+，别的都不要 —— `--depth 1` 是 35 MB 而不是 115 MB）：

```bash
git clone --depth 1 https://github.com/nickhuang99/gopi.git && cd gopi && make build
./bin/gopi --version
```

然后两种方式一样（`gopi`：从源码构建又没 `make install` 的话就是 `./bin/gopi`）：
`gopi config setup` → 把 DeepSeek API key 填进 `~/.gopi/settings.json` → `gopi chat`。

**其余说明都在 [INSTALL.md](INSTALL.md)（中文补充：[INSTALL.zh-CN.md](INSTALL.zh-CN.md)）：** 预编译包与 `sha256sum` 校验、先装 Go、为什么只用 DeepSeek
以及缓存命中价为什么决定账单、自带 key（DeepSeek / GLM / 其它 Anthropic 兼容端点）、可选的语音输入
（独立的火山引擎账号）、`/voice` 与 `/tts` 用法，以及「哪些平台没测过」的诚实清单。

### 为什么只用 DeepSeek——缓存命中价才是编程 agent 的命门

编程 agent 不是聊天机器人：它在长任务的**每一次**请求里都要重发不断增长的上下文。实测一次 61 次请求的
worker 运行中，98.43% 发出去的内容是它已经见过的 —— 所以决定 agent 花多少钱的，不是输出价，而是
**缓存命中输入 token 的价格**。DeepSeek 的缓存命中是 0.02 元/1M，别家 0.115–0.23（便宜 5.8×–11.5×）；
完整价目表、单会话成本拆分和 GLM 对照见
[INSTALL.md](INSTALL.md#why-deepseek-and-why-cache-hit-rate-is-the-whole-ballgame)。

---

## 它能做什么

顶层动词是 **13 个**，这个数是数出来的，不是记出来的：`gopi -h` 的 `Commands` 块里
点了 12 个词（`chat`、`config`、`memory`、`notify`、`screen`、`screen-replay`、
`session`、`task`、`tool`、`ui_state`、`web`、`worker`），`Usage` 块点了第十三个
`gopi version`。本页按**你想干什么**分组，而不是按 CLI 碰巧怎么组织 —— `gopi -h`
才是完整清单，也是"某个命令到底存不存在"的唯一权威。这个唯一的门下面挂着
**18 个 `gopi tool` 命令**（`gopi tool -h`：15 个 direct + 3 个 grouped）。

下面每一条命令都**真的能跑**，没有一个是示意。

同一个命令可能出现在两个标题下：分组按的是**你的目的**，一个命令可以服务两个目的。

### 1. 和一个 agent 对话

| 我想 | 命令 |
|---|---|
| 交互式地用 | `gopi chat` |
| 一次干完一件小事，不进循环 | `gopi chat --once -p "把这个函数的错误分支补上"` |
| 用浏览器而不是终端 | `gopi web --addr 127.0.0.1:8080` |
| 把控制台画的东西读成单元格网格 | `gopi ui_state --json` |

### 2. 派活，并盯着它

| 我想 | 命令 |
|---|---|
| 交出一件活得比这次对话更久 | `gopi task submit "<这件事>"` |
| 看某件活现在走到哪一步 | `gopi task show <id>` |
| 它背后那个进程真的还活着吗 | `gopi task status <id>` |
| 找没人认领的活 | `gopi task list --status pending` |
| 无人值守地消费队列 | `gopi worker` |
| 在账本里搜过去干过的活 | `gopi task search "<你记得的关键词>"` |
| 收掉一件已完成的活，保留它的记录 | `gopi task archive <id>` |
| 清理已完成任务的工作目录 | `gopi task sweep-worktrees` |

### 3. 记住，以及查东西

| 我想 | 命令 |
|---|---|
| 让它记住一条可复用经验 | `gopi memory store --topic "..." --question "..." --answer "..."` |
| 问它以前是否碰到过 | `gopi memory search "为什么 build 会红"` |
| 给召回的经验投票：有用 / 没用 | `gopi memory feedback <id> --useful` |
| 换模型后重算一行的索引 | `gopi memory backfill-tokens` |
| 找某个符号的**定义** | `gopi tool code-search <Symbol>` |
| 全文搜索代码树 | `gopi tool keyword_search "<pattern>"` |
| 查某一行是谁写的、为什么 | 会话内 `git_blame` 工具；命令行 `git blame` |

### 4. 证明当时到底发生了什么

这是大多数 harness 没有的那一组，也是那 13 个动词里有两个存在的理由。

| 我想 | 命令 |
|---|---|
| 列出跑过的会话 | `gopi session list` |
| 一轮一轮读一次运行 | `gopi session log --last` |
| 发给模型的原始字节 | `gopi session raw --last` |
| 花了多少，含命中率 | `gopi session stats --last` |
| 接着一段被打断的对话 | `gopi --session <id>` |
| 回放一段录下来的屏幕 | `gopi screen replay <id>` |
| 逐字节对比两份录制 | `gopi screen-replay --verify A B` |
| 我正在跑的是哪个构建？ | `gopi version` |
| 给另一个会话投递消息 | `gopi notify --session <id> --message "..."` |
| 读任务事件流 | `gopi notify events` |

### 5. 让它看得见屏幕，并在上面动手

| 我想 | 命令 |
|---|---|
| 捕获当前桌面 | `gopi tool capture --screen --out s.png` |
| 捕获它自己所在的那个终端 | `gopi tool capture --self` |
| 操作桌面 | `gopi tool act move 100 100` |
| 读出图片里是什么 | `gopi tool vision_analyze <image>` |
| 在一张已有 PNG 上画标记 | `gopi tool annotate in.png --out marked.png --mark "rect:200x40+14+13::fixed"` |
| 给网页截图（无头，不碰真实屏幕） | `gopi tool shot --url https://example.com` |
| 把文本渲染成图片（支持中日韩） | `gopi tool text2img <input.txt>` |
| 把 PNG 帧拼成一个动画 GIF | `gopi tool gif --frames a.png,b.png,c.png --out out.gif` |
| 转写音频 | `gopi tool voice_input <audio>` |
| 搜索 / 抓取网页 | `gopi tool web search "<查询>"` |

### 6. 配置它、数清它、关住它

| 我想 | 命令 |
|---|---|
| 看**实际生效**的配置，以及每个值是哪条通道定的 | `gopi config show` |
| 测量这台机器并描述它的环境 | `gopi config env` |
| 把一台新机器准备好 | `gopi config setup` |
| 给 shell 装补全 | `gopi config completion bash` |
| 所有环境变量，一张表 | `gopi --help-env` |
| 任意动词的用法 | `gopi <verb> -h` |
| 拿 token 数和 provider 自己报的数对照 | `gopi tool tokens --session <session-id>` |
| 在私有 profile 里跑一次，不污染主账本 | `gopi tool sandbox run --label probe -- <cmd>` |
| 看临时目录里哪些可以回收 | `gopi tool scratch-gc --dry-run` |
| 把一个 OpenAI 上游当 Anthropic 端点提供出去 | `gopi tool proxy --upstream openai` |

`tool` 里有两个是**故意内部化**的 —— `gopi tool -h` 正好把这两个标成 `(internal)`：
`scratch-gc` 和 `ledger-window`。`screen_capture` 是 `capture` 的整屏拼写，
`text2img-verify` 用来检查渲染器自己的像素精度。它们都是真的、都能跑；它们的输出是
本仓库自己那些 gate 的契约，所以脚本可以依赖它，人不必。把它们列在这里而不是藏起来，
是因为一个没有门的"能力"只能靠单元测试来测。

---


## 边界

gopi **不是**「什么都能」。下面这些是刻意的取舍，不是待办事项：

- **没有 MCP。** 有一个插件树，但没有 Model Context Protocol 客户端。加 MCP 意味着
  一个新协议加一个常驻连接，这与「零依赖、单二进制」相冲突。**是在等裁决，不是在等实现。**
- **在线安装脚本是唯一一个不编译直接发布的代码 —— 而且它校验 sha256。** `install.sh` 是一个约 10 KB
  的 POSIX shell 脚本：下载 release 二进制、核对发布的 sha256、验证它能执行、放进 `~/.local/bin`。
  它**不**验证签名（没有签名密钥），所以校验和只算传输完整性的检查，不是来源证明。从源码构建是另一条
  受支持的路径。
- **它不会替你在别人的机器上装软件。** 取证、探测、验证都允许；
  「装一个第三方 agent 好让某个测试能跑一次」是明确禁止的。
- **不承诺在设备压力下的延迟。** gopi 不为测量什么而制造负载，所以对争用下的性能不作任何声称。
- **平台收敛到两个，但只有一个真跑过。** 唯一**跑过**的组合是 Linux x86-64。Linux ARM64 会构建并发布
  —— 已实测能编译、能带上版本戳，但**没有**实测能执行，因为 CI runner 是 amd64 且没配模拟器。
  macOS 自 2026-11-23 起**能交叉编译**（darwin 的平台拆分：`Fsid.Val` vs `X__val`、`Statfs_t.Type`
  的符号性、`Ctimespec`/`Mtimespec`、缺失的 `Pdeathsig`），实测产出可用的 arm64 Mach-O ——
  但**从未在 macOS 上运行过一次**，所以它是「能构建」而非「能用」。
  Windows 仍然**编译不过**，且缺口不在语法：rlimit、`O_NOFOLLOW`、一批 statfs 调用点在
  Windows 上没有对应物，需要真机制。
- **这个公开导出仓不带测试套件。** `make test` 跑的是 `go build ./...` 加 `go vet ./...` ——
  在纯产品代码上唯一有意义的两项检查。`_test.go` 与 `internal/standards/` 留在了私有树里。
  **这些文档里引用的任何 `go test` 命令，点名的测试都不在本仓库中：它会打印
  `no tests to run` 并退出 0。那是空转的绿灯，不是通过的检查。** 请用跑二进制的方式验证行为。

---

## 文档

| 你想知道 | 去哪看 |
|---|---|
| **在一台新机器上装起来，以及到底需要什么** | [`INSTALL.md`](INSTALL.md) · [中文补充](INSTALL.zh-CN.md) |
| **每一个 CLI 动词的完整用法** | [`COMMANDS.md`](COMMANDS.md) —— 439 行，按动词排列 |
| **每一个配置键的默认值、优先级、以及读它的那行代码** | [`CONFIG.md`(raw)](https://raw.githubusercontent.com/nickhuang99/gopi/master/CONFIG.md) —— 1770 行。GitHub blob 页面拒绝显示这么大的文件，请用 raw 链接或 `gopi --help-env`。 |
| **某个子系统的正式说明** | [`man/`](man/) —— 15 页 |
| **代码为什么长这样** | [`PROJECT.md`](PROJECT.md) —— 40 条编号工程约束（`grep -c '^## Rule ' PROJECT.md`） |
| **设计决策背后的实测** | [`devdoc/`](devdoc/) —— 每份文档第 1 行声明自己的 doc-class |
| **改了什么** | [`CHANGELOG.md`](CHANGELOG.md) |
| **这个项目为什么存在（作者原话）** | [项目宣言](https://www.staroceans.com/video/wechat/script/GOPI%E6%98%B5%E7%A7%B0%E7%8B%97%E5%B1%81%E9%A1%B9%E7%9B%AE%E5%AE%A3%E8%A8%80.html) —— 视频、音频、中英文文本，以及三家 AI 对它的解读 |

> 上表中的数字来自 `wc -l <file>`、`ls man/*.md | wc -l` 与 `grep -c '^## Rule ' PROJECT.md`。请自行重跑；
> 这个导出仓不带任何能发现数字过期的门。

---

## 报告问题

**维护信箱是 <nickhuang99@gmail.com>** —— 一个社区支持地址，适合提问题、报 bug、反馈
你不愿公开贴出的问题。写信前请先看：

1. **主题格式写 `[gopi] <一句话摘要>`**（例如 `[gopi] install.sh 在 Debian 12 上失败`）。
   主题标签只是一个分类/排序标签 —— 表示这是维护信箱的来信；**它不是身份凭据，也不授权
   任何操作**。
2. **用纯文本把问题说清楚**：你跑了什么命令、看到了什么、期望什么，以及版本
   （`gopi --version`）—— 不要发任何凭据、token 或隐私数据。
3. **能得到什么预期**：
   - **我们会看信箱**，但**回复是尽力而为、可能较慢**——不承诺 SLA，也不保证回复时间；
   - **来信是请求，不是命令。发到信箱的内容不会被自动执行**，也不会被当作 agent 指令
     处理——先登记、由人复核，再决定是否处理；
   - 没有写 `[gopi]` 主题标签的邮件不会进入维护队列。
4. **安全漏洞**：不要把未修补漏洞的细节发到公开地址；请开 GitHub issue（或先私下联系维护者），
   并注明这是安全问题。

只有一小批预先批准的地址（维护者自己的渠道）被当作已认证的私密通道、可直接处理；其余所有
来信（包括带 `[gopi]` 标签的）都走上面的人工复核流程。这个信箱不是支持合同，也不是「让
人替你跑活」的入口。

---

---

## 参与和社区

- **参与贡献** —— [`CONTRIBUTING.md`](CONTRIBUTING.md) 列出了几个 *一小时内可以完成的
  good-first contribution*（跑一遍快速上手并报告结果、认领 `good first issue`、修一处文档缺口、
  加一个能真跑的示例）。
- **Discussions** —— <https://github.com/nickhuang99/gopi/discussions>：提问、想法、"我的工作流还缺什么"，
  路线图是在这里校准的。
- **Issues** —— bug / feature / question 模板在
  [`.github/ISSUE_TEMPLATE`](.github/ISSUE_TEMPLATE)；报 bug 请带上 `gopi --version`、确切命令和原始输出。

## 状态

`v0.5.2` —— 第一个公开版本。在活跃开发中：接口会变，但每一次变化都记在 `CHANGELOG.md`。

```bash
$ ./bin/gopi --version
v0.5.2
go: go1.24.0
platform: linux/amd64
revision: <你构建时那个提交>
```

`revision` 在构建时写死，所以它指的是**你的**二进制来自哪个提交 —— 这就是它不写在这份文档里的原因。

## 许可证

MIT —— 见 [`LICENSE`](LICENSE)。

## 常见问题（FAQ）

### 连本地 Ollama / OpenAI 兼容模型报 `404 page not found`

gopi 说的是 **Anthropic Messages API**：默认 POST 到 `{base_url}/anthropic/messages`。
而 Ollama 的 Anthropic 兼容端点在 `/v1/messages`，OpenAI 兼容端点在 `/v1/chat/completions`。

如果你把 `base_url` 写成 `http://127.0.0.1:11434/v1`（OpenAI 风格的 base），gopi 会拼出
`http://127.0.0.1:11434/v1/anthropic/messages`，Ollama 没有这个路由 —— 于是 404。
模型端点回 404 说明是**路径/协议不匹配**，不是模型慢。

**解法（Ollama，Anthropic 兼容）**：把 `base_url` 末尾的 `/v1` 去掉，并加 `messages_path`：

```json
{
  "base_url": "http://127.0.0.1:11434",
  "messages_path": "/v1/messages",
  "model": "<你的模型，如 qwen3-coder>",
  "api_key": "ollama"
}
```

`messages_path` 是 settings.json 专用键（见 `CONFIG.md`）：非空时请求 URL 就是
`{base_url}{messages_path}` 原样拼接 → `http://127.0.0.1:11434/v1/messages`。
参考：[Ollama: Anthropic compatibility](https://docs.ollama.com/api/anthropic-compatibility)。

**如果你的服务只支持 OpenAI 协议**（没有 Anthropic 端点），用 gopi 的协议代理挡在前面：

```bash
gopi tool proxy --upstream openai \
  --openai-base-url http://127.0.0.1:11434/v1 \
  --openai-model <model> --openai-key <key> --listen 127.0.0.1:8099
```

然后把 `base_url` 指向 `http://127.0.0.1:8099`。

**怎么判断我的端点说哪种协议？** 发一个 Anthropic 形状的请求试试：

```bash
curl -s http://127.0.0.1:11434/v1/messages \
  -H 'content-type: application/json' -H 'anthropic-version: 2023-06-01' \
  -d '{"model":"<m>","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}'
```

它能回答 → 端点说 Anthropic 协议（用 `messages_path=/v1/messages`）；只有 `/v1/chat/completions`
能回答 → 是 OpenAI 协议（用 `gopi tool proxy`）。
