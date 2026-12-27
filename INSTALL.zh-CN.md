<!-- doc-class: normative -->

# 安装 gopi（中文补充）

英文完整版：[INSTALL.md](INSTALL.md)。本页是 `INSTALL.md` 中**模型接入、DeepSeek 价卡、自带 key、
语音输入**几节的中文原文；安装步骤（预编译包、从源码构建、`sha256sum` 校验）以 `INSTALL.md` 为准。

---

### 为什么只用 DeepSeek——缓存命中价才是编程 agent 的命门

编程 agent 不是聊天机器人：一次长跑里，上下文在**每一次**请求中都要重发一遍。实测一个
61 次请求的 worker 会话，单次请求的 prompt 在 66,198 到 108,579 token 之间；整场跑下来，
发出去的 token 里 98.43% 都是已经见过的。所以决定 agent 成本的从来不是输出价，而是
**缓存命中输入 token 的价**。

这是 gopi 二进制里带的价卡（元 / 百万 token，`internal/pricing/pricing.go`）：

| | 缓存命中 | 输入未命中 | 输出 |
|---|---|---|---|
| **DeepSeek-V4.1-Flash**（空闲） | **0.02** | 1 | 4 |
| DeepSeek-V4.1-Flash（高峰 ×2） | 0.04 | 2 | 8 |
| GLM-5.3-flash（原价） | 0.23 | 0.8 | 2.8 |
| GLM-5.3-flash（五折窗口） | 0.115 | 0.4 | 1.4 |

命中价 0.02 对别人 0.115–0.23，是 **5.8 到 11.5 倍**的差，而且正好差在占大头的那一项上。
这就是这个项目围绕 DeepSeek 构建、对其他模型只是**能认**的原因 —— 这不是值得骄傲的
兼容性限制，是一个测量结果。

代价因此可以逐会话看得见，并按官方价卡计价：

```console
$ gopi session stats <session-id> --cost
cache          98.43% hit (5.28M) / 84K miss
total cost     0.3601 元 @ CNY
  cache hit    0.1057 元  (5.28M tokens)
  input miss   0.0842 元  (84K tokens)
  output       0.1703 元  (43K tokens)
money split    29.3% / 23.4% / 47.3%
```

看第一对数字：**token 多 62.8 倍，钱只多 1.26 倍**。5.28M 命中 token 花了 0.1057 元，
那 84K 未命中花了 0.0842 元。**如果这 5.28M 全按未命中计费，同一次运行要花 5.54 元
而不是 0.36 元 —— 15 倍的差，只取决于供应商那边的缓存有没有留住。** 这不是调参细节，
而是「能不能把一个 agent 一直开着跑」的分界线。

两句必须说清的限定。**98.43% 是 DeepSeek 服务端的 prompt 缓存命中率**，读的是 API
自己的 usage 字段，不是 gopi 实现的什么优化；gopi 做的事是把它量出来、按价卡算成钱、
并且拒绝报一个自己没观察到的数（见 [`examples/token-and-cache/`](examples/token-and-cache/)：
自家分词器算出的数与服务端计费数在 61 次请求上逐一相等，diff 全为 `+0`）。另外
**gopi 确实能说 GLM** —— `glm-*` 模型名会路由到 Anthropic 兼容端点
（`internal/deepseek/claude_client.go`），上表也带在二进制里，所以一次在促销期内
计费的会话，会按当时的促销价算，而不是按今天的牌价。想用 GLM 就用，我们只是不假装
两者一样贵。

### 自带 key

gopi **不附带任何凭据**。它围绕 **DeepSeek** 构建；key 是你自己的，去
<https://platform.deepseek.com/> 拿。（源码 clone 里的 `settings.example.json` 带的是占位符
`PUT-YOUR-OWN-DEEPSEEK-KEY-HERE`，要替换掉它 —— 它从来不是真 key。）

```bash
gopi config setup                 # 从模板生成 ~/.gopi/settings.json（幂等）
$EDITOR ~/.gopi/settings.json     # 把 "api_key" 设成你的 key，然后跑 gopi config show 确认
```

如果你 clone 了仓库，`settings.example.json` 是一份更完整的带注释模板（还带可选路径/notify/语音键）——
把它拷到 `config setup` 刚生成的文件上，再把 `PUT-YOUR-OWN-DEEPSEEK-KEY-HERE` 占位符换掉。**预编译安装
（`install.sh`）不带仓库文件，磁盘上没有 `settings.example.json`**，要改的就是 `gopi config setup`
写下的那份模板。

或者不改文件，用环境变量：

```bash
export ANTHROPIC_AUTH_TOKEN='sk-your-own-deepseek-key'
export ANTHROPIC_BASE_URL='https://api.deepseek.com/anthropic'
```

去 <https://platform.deepseek.com/> 拿 key：登录后左侧菜单点 **API keys**，点 **Create API key**，
起个名字，立刻复制——完整 key 只显示一次；丢了就删掉重建。账户还要有余额调用才会成功（充值也在平台上）。
按钮文案可能变化，以网站实际显示为准。**gopi 是自带 key 的工具：账号是你的，花费是你的，
我们这边不做任何代理。**

没有 key 时 gopi 照样能启动，所有不调用模型的命令照样能用 —— 它会告诉你缺哪个 key，
而不是静默失败（`gopi config setup` 会标出这个 profile *还没 run-ready* 并点出要填的文件和字段；
`gopi chat` 退出 1 并报 `deepseek: ANTHROPIC_AUTH_TOKEN not set`）。

**模型指向谁。** 下面三行是这里有真实依据的供应商；其余你读到的，要么是兼容协议的
再包装（表格最后一行），要么 gopi 根本没有证据。

| 供应商 | 怎么接进来的 | 你需要什么 | 状态 |
|---|---|---|---|
| **DeepSeek**（推荐，gopi 围绕它构建） | 一等公民，按上面那张价卡计价 | 去 <https://platform.deepseek.com/> 拿 key（**注册说明就是上一段**，没有别的要装） | **正式支持** |
| **GLM**（智谱） | `glm-*` 模型名路由到 Anthropic 兼容端点 | 去 <https://bigmodel.cn/> 拿 key，`"model": "glm-5.3-flash"` | **正式支持** |
| **腾讯 hy4**（`hy4-preview`） | Anthropic 兼容端点 | 你自己的端点和 key | **能连、未计价** —— 它没有价卡条目，所以 gopi 照样报这次会话，但不算它的钱 |
| 任何 Anthropic / OpenAI 形状的服务 | `gopi tool proxy`（见下方命令表） | —— | 你自己的安排，不是 gopi 的承诺 |

**你只需要记一个模型名：`deepseek-flash`。** 它就是 DeepSeek-V4.1-Flash。
旧教程里写的 `deepseek-v4-flash` 和 `deepseek-v4-pro` 都是**历史名**，现在都路由到
同一个模型、同一个价 —— 它们是同一条路由，不是三个可选模型，配置文件里写着它们不必改。

整个文件就是三行：

```json
{ "api_key": "sk-...", "base_url": "https://api.deepseek.com/anthropic", "model": "deepseek-flash" }
```

### 语音输入（可选，而且它**不是** DeepSeek）

听写是一套**独立子系统，有自己的账号、自己的账单**。两个引擎，都不是 LLM 供应商：

| 引擎 | 磁盘上的权重 | 音频是否离开本机 | 你需要什么 |
|---|---|---|---|
| `--engine recording`（**默认**；旧名 `doubao`） | **0 B** —— 什么都不用下载 | **是**，会上传 | 火山引擎（字节）**API key**（录音文件识别，`volc.seedasr.auc`） |
| `--engine sauc`（`settings.example.json` 选的就是它） | **0 B** | **是**，会上传 | **旧控制台的那一对** —— app id + access token（`volc.seedasr.sauc.duration`） |
| `--engine local` | **磁盘 1.7 GB**（每次运行加载 910 MB） | **否** | 那些权重文件，外加一个约 6 MB 的运行时，得自己编译 |

**云端引擎。** 语音转文字走的是火山引擎（豆包 ASR），**不是 DeepSeek**。
不同厂商、不同控制台、不同发票。

**凭据去哪儿拿、引擎选哪个。** 打开
<https://console.volcengine.com/speech/new/overview?projectName=default> —— 这是豆包语音
控制台的总览页，也就是开通服务的地方。这条链接是唯一一条我们有出处的：厂商自己的计费页
原文就写着「免费试用及服务开通等操作均需手动前往豆包语音控制台开启」。我们**故意
不**印一条带 resource id 的深层 URL。**控制台里实际看到什么菜单就以什么为准** —— 菜单
路径我们不替你编。

**用 `recording`。** 它是默认值，只要**一个** API key，什么都不用下载，而且是我们真正
跑通过的那条路。只有当你手上已经有旧控制台的那一对（app id + token）、并且特别需要 v3
流式产品线时，才去选 `sauc` —— 那是**另一条产品线、另一种凭据形状**。一段能用的配置：

```json
{ "audio_engine": "recording", "audio_engine_param": { "recording": { "api_key": "..." } } }
```

这段配置有一句要说明。`settings.example.json` 选的是 `sauc`，那**不是错的**：它自己的
`_voice_optional` 注释已经把两条产品线、两种凭据形状都写全了 —— 缺的是 README 这一层的
指向，也就是你现在读到的这段。

**`audio_engine` 留空不等于「关掉」，而是走默认值。** 缺省或被写成空串时会解析成
`recording` —— 云端**批量**引擎，上传到
`https://openspeech.bytedance.com/api/v3/auc/bigmodel/submit`。它的凭据是一个 API key，
按三级取：`audio_engine_param.recording.api_key`，然后是 `$GOPI_AUDIO_KEY_FILE` /
`audio_engine_param.recording.key_file` 指定的文件，最后是**遗留文件**
`~/.doubao/apikey.txt` —— 所以一台曾经跑过别的豆包工具的机器，会在自己**完全没配语音**
的情况下照样上传。只有在**三级都取不到 key** 时，它才会在采集音频**之前**拒绝
（2026-11-30 用空 `$HOME` 实测：`doubao engine needs an API key: <path>`）。
无论哪种情况，gopi 其余部分都不受影响：所有不做转写的命令根本不碰这个子系统。

**`settings.example.json` 选的是 `sauc`**，所以它里面写的 endpoint 和 resource id
**确实会被读取**。`sauc` 是 v3 **流式**引擎，凭据形状不同 —— 要旧控制台的**那一对**
（`audio_engine_param.sauc.app_id` + `.token`，或遗留文件 `~/.doubao/v2_voice.env`）。
上面那个单 key 该端点不认：厂商以 HTTP 403 `requested resource not granted` 回答（这一条录自
`internal/config/audio_engine_param.go` 的 2026-10-13 实测，**本 run（2026-11-30）没有复测** ——
没有那对凭据时运行在发请求之前就退出了，到不了线上；当天实测到的是**那一对凭据这条通道本身**：
填进一对假的 app id + token 后凭据检查通过、采集了 32000 字节，端点才在 WebSocket 升级处拒绝，
`401 Unauthorized: {"error":"load grant: requested grant not found in SaaS storage"}` ——
也就是说它读的确实是这一对，配错了是在线上失败，不是在前置检查处失败）。
没有配这对凭据时，`sauc` 运行会在发出任何音频**之前**被拒绝（2026-11-30 实测：
`the sauc engine needs a credential (<path>): ... no such file or directory`）。
想回到批量引擎，把 `"audio_engine"` 设成 `"recording"`。

**本地引擎。** Fun-ASR-Nano（SAN-M 编码器 + Qwen3-0.6B），通过官方 FunASR 的
**llama.cpp** 运行时跑在你自己的 CPU 上 —— 磁盘上 1.7 GB 权重（每次运行加载 910 MB）
永不出磁盘，音频永不出本机。
同一段音频、同一个打分器，实测：

```
Fun-ASR-Nano（本地）   CER 1.58%   0.32x 实时
whisper-small          CER 5.14%   0.95x 实时
whisper-medium         CER 2.77%   3.4x  实时
```

精度比 whisper-medium 还好，算力只要它的十分之一。代价是诚实的，而且**是部署代价，
不是质量代价**：你得自己弄到权重（磁盘 1.7 GB）、自己编译一个 C++ 运行时。gopi 既不分发、
也不替你下载。

gopi 按顺序找本地部署：

```
<gopi 配置目录>/voice          即 ~/.gopi/voice   ← 优先
$HOME/work/funasr-models                        ← 旧位置，只读
```

两处都没有时它**不加载任何东西**，而是点名缺哪个文件、告诉你该放进哪个目录，
并告诉你怎样完全不需要它（`--engine doubao`）。接近 2 GB 的权重加一个外来的运行时，
**没装是正常的**，gopi 就是这么对待它的 —— 而不是当成装坏了。

**如果你根本不需要听写，这一整节可以跳过。** gopi 里没有别的东西碰它。
细节见 `devdoc/doubao-audio-endpoint-credential-config.md` 与
`devdoc/audio-engine-config-surface.md`。

### 验证安装

```bash
gopi config setup     # 幂等准备；报告 run-ready 还是 NOT run-ready
gopi config show      # 实际生效的配置，以及每一个值是被哪个通道决定的
gopi chat             # 开始对话（需要 key —— 见上文「自带 key」）
```

`gopi config show` 打印的是**解析后的结果**，不是文件内容，而且每个值旁边写着哪个通道赢了
（命令行 flag / 环境变量 / settings.json / 默认值）。当行为和你在文件里写的对不上时，
读那一页。

**平台：Ubuntu 22.04 LTS、x86-64、Go 1.24.x** —— 唯一跑过的组合。
macOS、Windows、ARM、其他发行版都没测过；诚实清单在 [`INSTALL.md` §6](INSTALL.md)。

### 语音：对着它说，听它念出来（1/2/3）

`gopi chat` 默认就带工具在跑。语音是叠在上面的两件事，只要一个 key（你已经填好的
那个 DeepSeek key）就能用 —— 模型端点是 DeepSeek 时：

**听写（语音 → 文字）。** 在 `gopi chat` 里：

1. 输入 `/voice` 并回车 —— 进入语音模式（状态行变成 `rec`）。
2. 说话。每一段识别结果会**追加**到输入行；屏幕上 `rec` 表示正在录，`stt` 表示在转写。
3. 按 **Esc** 停止，再按 **回车** 把这一行发出去。（`/voice stop` 也能停。
   只打 `/v` 会弹补全菜单，里面有 `/voice` 和 `/version` 两项 —— 写全 `/voice`，
   或在菜单里选它再回车。）

**朗读回复（文字 → 语音）。** `/tts` 对 DeepSeek 模型是**默认开启**的（每轮把模型的
最终回复念出来）：

- `/tts` —— 本次会话里开关切换
- `/tts off` —— 关掉（在开放办公室里用这个）
- `/tts on` —— 再打开
- `/tts status` —— 当前状态

想永久关掉，三个通道任选：命令行加 `--no-tts`、环境变量 `GOPI_CHAT_TTS=0`、
或 `settings.json` 里 `"chat_tts": false`（行见 [CONFIG.md](CONFIG.md)）。
非 DeepSeek 模型启动时 `/tts` 是关的、并且不打任何提示行；`/tts` 只念最终回复，
**不念思考过程**，而且 `/voice` 正在录音时它会跳过朗读。

**配置文件在不同系统上放哪。** Linux（macOS 若从源码构建则相同，未实测）——
`~/.gopi/settings.json`。Windows 用 WSL，按 Linux 的路径来；原生 Windows 版本不存在。
设 `GOPI_HOME=/some/dir` 会把整个 profile 移到 `/some/dir/.gopi/`（配置文件、账本、
会话一起）；`GOPI_SETTINGS` 只指定那一个配置文件。`gopi config show` 会打印实际
生效的是哪一个文件。

---
