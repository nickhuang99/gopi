![gopi chat in action](chat-in-action.gif)

# chat-in-action — 一次交互式会话的完整一轮

上面这段 GIF 画的是**一次真实的 `gopi chat` 会话**，500×256，4 帧，每帧停留 3000 ms。
四帧就是那一轮的开始、执行、执行、收尾。

但它现在**不再是屏幕截图的像素**：这张图由树里的文本帧源（`frames/f1..f4.txt`）经
`frames/build.py` 重新渲染而成 —— 内容取自那次会话，字节由配方生成。这个区别要
说清楚，因为两件事的证据强度不同：截屏能证明"当时屏上长这样"，渲染只能证明
"配方这么描述"。取舍是刻意的 —— 截屏把主机名烤进像素，事后只能手工涂改且无法反证；
文本源让脱敏变成一条能跑的 grep（见下）。

文件本身可验：`examples/chat-in-action/chat-in-action.gif`，48311 字节。

这张图里的主机名、peer 别名和 home 目录都写成了占位符（`<hostname>`、`<peer>`、
`<home-dir>`），帧源在 `frames/f1..f4.txt`，渲染配方是 `frames/build.py` ——
脱敏是**源文本的属性**，不是事后涂像素，所以它可以被 grep 反证。

## 帧 1 —— 输入还没发出去

```
you> 请完成五步任务：1) 数 internal/agent 的 .go 文件数
hy4-flash · turn0 · no tool · ctx72k/200k · 0.7s · ready
```

底部状态栏是这一帧最值得看的证据：

- `turn0` —— 一个回合都还没开始。**一个回合 = 一次模型调用**，这是它计数的单位。
- `no tool` —— 还没有任何工具被调用。
- `0.7s · ready` —— 光标在等，不是在跑。

所以这一帧证明的是：**输入行的内容在被提交之前，就已经完整显示在屏幕上了**。
（这个区别在别处付过代价：曾经有报告断言"输入行是 `you> /voice`"，而实测
`screen.lines[22] = 'you>'`、长度 4 —— 输入行为空，只有提示符。光看一张图猜提示符
后面的内容，会猜错。）

## 帧 2/3 —— 一轮真的在跑

状态栏换成：

```
hy4-flash · turn1 · q_bash_cd_<home-dir>/... · ctx71k/200k ↑8k 5s
```

四个字段各自是一个事实：

| 字段 | 意思 |
|---|---|
| `turn1` | 第一次模型调用已经开始 |
| `q_bash_cd_<home-dir>/...` | 模型要调 `bash`，参数以 `cd <home-dir>/…` 开头 —— **这一格是排队中的工具调用本身**，不是"正在思考" |
| `↑8k` | 上行 8k token —— 缓存不是估算，是 provider 报回来的字段 |
| `5s` | 这一轮已经跑了 5 秒 |

这一帧里**没有工具结果**：唯一带 `⏺` 的那一行是模型自己写的计划
（`⏺ 计划：每个目录顶层各跑一次 find …`），计划不是结果。工具调用还在队列里。
把"状态栏出现 `q_bash_…`"读成"bash 已经跑完"，是把排队读成了完成。

## 帧 4 —— 答案，然后退出

```
五步全部实测完成：internal/agent 284、internal/tools 980、
internal/config 112、cmd/agent 1040，合计 2416 个 .go 文件（口径
为各目录顶层、不含子目录）。

[/IMPORTANT]
· 口径是最大的歧义点：-maxdepth 1 只数顶层，递归数会明显更大，
  结论里已标明口径。

you> /quit█
> /quit (alias of /exit)
  nothing to move to -- the only match
hy4-flash · turn1 · no tool · ctx72k/200k · ↑80k↓63k 6s · ready
```

三件值得注意的事，都不是"它答对了"这种话：

1. **它自己声明了口径。** 计数命令是 `find <dir> -maxdepth 1 -name '*.go'`，所以答案是
   "顶层、不含子目录"。同一棵树换个口径就是另一个数 —— 报告里写明口径，比数字本身重要。
2. **`[/IMPORTANT]`** 是这一轮的笔记索引结束标记：每个回合都写一条一行摘要，
   `gopi session notes "<query>"` 以后可以按它找回这一轮。
3. **数字属于那一次录制。** 这些值来自录制当时的那棵树（`~/work/gopi`，那个 revision）。
   换一棵树就会变 —— 所以要复现，跑命令，别抄数字：

```console
$ for d in internal/agent internal/tools internal/config cmd/agent; do
    printf "%s %s\n" "$d" "$(find "$d" -maxdepth 1 -name "*.go" -type f | wc -l)"
  done
internal/agent 79
internal/tools 328
internal/config 47
cmd/agent 264
```

（上面这段是导出仓 `master` 在 `e23eb396` 这个 revision 上的输出。它和 GIF 里那棵树
不是同一个 revision，所以数字不同 —— 这正是"抄数字会错、跑命令不会"的例子：
这几个数会随树长大而变，命令不会。）

`/quit` 那一行的 `nothing to move to -- the only match` 是补全器在说：你敲的 `/quit`
只有一个匹配项，没有第二个候选可以跳过去。它不是错误。

## 怎么重建这张图

四帧都是**树里的文本**，用 gopi 自己的两个动词渲染合成 —— 没有 ffmpeg、没有
ImageMagick、没有 Node。一帧是一次 `text2img` 调用：

```bash
gopi tool text2img frames/f1.txt frames/f1.png \
    --size 10 --cols 80 --lh 20 --lines 12 --margin 8 \
    --font /usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf
```

`frames/build.py` 就是这张图被造出来时用的配方 —— 它渲染四帧、把它们映射到深色底，
再合成一张 GIF（四帧，不是一帧）：

```bash
cd examples/chat-in-action && python3 frames/build.py
```

它打印 `500x256, 4 frames, 48311 B`，与本节上方的字节数一致。

三点值得先知道：

- **脱敏在源里，不在像素里。** 主机名写作 `<hostname>`、peer 写成 `<peer>`、home
  目录写成 `<home-dir>`，所以反证是一条能跑的负控加一条正控：

  ```console
  $ grep -rnE '/home/[A-Za-z0-9_.-]+' examples/chat-in-action/frames/
  $ echo "exit=$?"
  exit=1
  $ grep -rc '<hostname>\|<peer>\|<home-dir>' examples/chat-in-action/frames/ | sort
  examples/chat-in-action/frames/build.py:2
  examples/chat-in-action/frames/f1.txt:2
  examples/chat-in-action/frames/f2.txt:1
  examples/chat-in-action/frames/f3.txt:1
  examples/chat-in-action/frames/f4.txt:0
  ```

  负控为空（帧源里没有任何具体 home 路径），正控非空（占位符确实在那儿；
  `f4.txt:0` 是对的 —— 退出那一帧不显示主机行）。
  具体主机名与 peer 别名同理：**拿本机那两个词跑一次同样的 grep，必须为空** ——
  本文不写它们，写出来就又是同一条泄露（这一版之前就犯过：说明文字自己带着禁用词
  进了仓库）。旧的像素形态两条都做不到。
- **text2img 画的是白纸黑字**，这张图的底是深色，所以 `build.py` 会把每一页按
  `GROUND_HEX`/`INK_HEX` 重映射 —— 那是本文件里唯一的像素运算，且是可逆的算术，
  不是重画。
- **画布钉在 500x256、每帧 3000 ms**，与本文开头写的一致；改几何会让这两句变假。

## 怎么重放

GIF 是给人看的：它是一张渲染出来的图，内容取自那次会话，但它本身证明不了任何东西。
要真正把一次会话回放出来（而不是看一张图），用 gopi 自己的录制：

```console
$ gopi session list                 # 找到一次跑过的会话
$ gopi session log --last           # 一轮一轮读它
$ gopi screen replay <session-id>   # 把录下来的渲染字节原样流回来
$ gopi screen-replay --verify A B   # 两份录制逐字节对比，报第一帧不同的地方
```

差别是本质的：**GIF 是给人看的，`screen replay` 是给机器验的。**
前者无法证明任何东西，后者可以 diff —— 实跑的样子是它把两边的帧数与字节数都打出来，
再给一句 `identical: N frames, M bytes`（不同则报第一帧分叉的位置）。
