<div align="center">

<p align="center"><img src="assets/brand/mynah-lockup.png" alt="Mynah" width="520"></p>


**开源数字人，开箱即用：从引擎到交付，全部开源。**

<img src="assets/demo/mynah-demo.gif" alt="Mynah demo" width="800">

<sub>公开演示频道实录：开口提问、唇形同步回答，随时可以插话打断。</sub>

<img src="assets/demo/mynah-luna-demo.gif" alt="Mynah FlashHead demo (Luna)" width="640">

<sub>FlashHead 引擎 + 内置半身预设 <b>Luna</b>：一张肖像，引擎渲染整头贴回头到腰画布；待机呼吸和害羞、笑、摇头、眨眼等动作在同一画布上烘焙，<b>本能层</b>在大脑组织语言时就选好动作。内置预设，控制台里直接发布成频道。</sub>

用一张肖像制作能实时对话、会做表情、能发布成链接的数字人。
引擎、控制台、交付链路全部开源。文档站：https://honwee.github.io/mynah/zh/

**开源、可嵌入的实时数字人引擎 — 全功能开放，无企业版墙。**

WebRTC 流式对话数字人：语音进、唇形同步视频出;形象/TTS/ASR/LLM 引擎可插拔,
支持视频训练新形象、声音克隆和可选的安装向导。

[English](README.md) · [快速开始](#快速开始) · [商业支持](#商业支持) · [许可](LICENSING.md)

</div>

> **2D 视频**默认使用 FlashHead 形象引擎，需要 **NVIDIA GPU（4090 级）**。
> 轻量 wav2lipLS 路径可跑在更小的卡上。**一个形象 worker 同时服务一路视频会话**，
> 部署规划请先读下面的[容量与扩展](#容量与扩展)。也可连接远程 worker，
> 或在浏览器里渲染 VRM 形象。

## 亮点

- **真实时，不是生成视频**：云端大脑在你说完 0.2 秒内接话，唇形视频 1 秒内开口，插话立刻停。内置语义轮次模型（Smart Turn v3.2）判断你是否真的说完。数字见下面的[性能](#性能)。
- **一张肖像，一个半身形象**：FlashHead 渲染整头贴回 720×1280 头到腰画布，待机呼吸与动作片段同画布烘焙，内置 Luna、Nova 预设；自己的肖像一步 prepare。
- **有本能，不只会答**：本能层在大脑还在组织语言时选好表情和动作，说完即做。接 Jev 认知模型，断网自动降级到零依赖的关键词规则。见 `docs/zh/guide/instinct.md`。
- **管理控制台**支持形象、声音、知识库（pgvector RAG + 精排）、频道发布、访问控制、并发配额、引擎池显存管理和会话监控。要在不重新发布的情况下更换视频频道的形象，需开启 `--allow-channel-avatar-edit`（默认关闭）。详见[发布频道](docs/zh/guide/channels.md)。
- **传一段视频做形象**：自动选最佳说话基底帧（MediaPipe，不用 InsightFace），烘出活的待机，列表里直接可选。带授权确认。
- **接进你的技术栈**：大脑可选本地 LLM、Qwen Realtime 语音到语音，或任意 **Pipecat** 流水线；形象/TTS/ASR 走 gRPC 与 OpenAI 兼容契约；自带 Python SDK、`pipecat-ai-mynah` 和 DeepSeek Harness 插件。
- **许可干净**：FlashHead（Apache-2.0）、MuseTalk 1.5（MIT）、自训 wav2lipLS 轻量档。见 [LICENSING.md](LICENSING.md)。

## 是什么

`cored`（Go 实时核心）通过 WebRTC 向浏览器推送媒体流。2D 视频会话中，`cored` 接收
offer → 与 Python 形象引擎建立 gRPC 会话 → 喂入 TTS 音频(文本直驱或 LLM
对话)→ 按 25fps 帧栅格回推 VP8/H.264+Opus。接上 ASR worker 和语义轮次
检测(判断用户"是否真说完了")即是完整的语音对语音闭环。`--db` 启用管理
控制台:配置热生效、知识库 RAG、可发布的访客频道。

全功能开源:**形象训练(传视频→提取最佳说话基底→可选用)、待机烘焙、
声音克隆、动作骨架库、RAG 精排**都在这一个 Apache-2.0 仓库里。

## 快速开始

从仓库根目录开始，选择一种模式。完整配置和验证步骤见[快速开始指南](docs/zh/guide/quickstart.md)。

| 模式 | 形象 worker | PostgreSQL | 浏览器效果 |
|---|---|---|---|
| 2D 访客页（`web/user`） | 本机或远端必需 | 直连会话可选 | 接收口型同步的 WebRTC 音视频 |
| 浏览器本地 VRM 预览（`web/vrm-demo`） | 无需 | 无需 | 本地驱动口型，无服务端会话 |
| VRM 实时频道（`web/vrm-demo`） | 无需 | 必需，支持 pgvector | 接收已发布的 `audio_only` 频道的 WebRTC 音频 |

**2D 访客页。** Linux 主机需安装 Git、Docker Compose v2、OpenSSL 1.1.1+，本机显卡需配置 NVIDIA CDI。在 `.env` 中把 `FLASHHEAD_DIR` 设为可写的绝对路径，`FLASHHEAD_GPU` 设为实际显卡编号（通常为 `0`），保留其他必填路径。

```bash
cd deploy/compose
test -f .env || cp .env.example .env
"${EDITOR:-vi}" .env
bash init-dev-tls.sh
bash setup-flashhead.sh --compose
docker compose up -d --build cored flashhead
docker compose logs -f cored
```

用远程 worker 时设置 `AVATAR_ADDR`，跳过本机显卡和 FlashHead 安装步骤，执行 `docker compose up -d --build cored`。看到 `cored listening` 后，打开[开发版 HTTPS](https://localhost:8455/)（自签证书），关闭「语音对话」，点击「开始连接」，选择「Echo 复读」并发送文字。EdgeTTS 需要联网。聊天需另接 LLM，麦克风输入还需 ASR worker。开发栈不配置数据库或管理控制台。

可选向导 `python3 deploy/setup/helper.py` 负责 LLM、TTS 和形象配置，不安装 ASR，也不初始化 TLS。模型路径、wav2lipLS 和生产部署见 [Compose 说明](deploy/compose/README.md)。

**浏览器本地 VRM 预览。** 准备 Python 3 和支持 WebGL 2、能访问 jsDelivr 的浏览器，启动静态文件服务。

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

打开[本地预览](http://127.0.0.1:8000/)，点击 **Play demo**，观察 Pip 随测试音开合嘴巴。无需 cored 或服务端显卡。

**VRM 实时频道。** 准备 Go 1.26、TTS 服务和独立数据库，将连接串写入 `DATABASE_URL`。给动态池分配一段空闲端口，即可在没有形象 worker 的情况下启动。

```bash
go run ./cmd/cored --listen 127.0.0.1:8020 --db "${DATABASE_URL:?set DATABASE_URL}" \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --tts http://127.0.0.1:8091 --voice zh-CN-XiaoxiaoNeural --stun= --ice-tcp 127.0.0.1:8444
```

通过管理 API [发布 `audio_only` 频道](web/vrm-demo/README.md#live-replies)，设置 slug 为 `avatar-lab`。打开[实时实验室](http://127.0.0.1:8020/?slug=avatar-lab)，点击 **Connect**，再用 **Speak** 朗读文字。浏览器根据收到的语音渲染口型，不上传麦克风或视频。

**云镜像一键体验（单机体验版）**：在 AutoDL 用 [Mynah 社区镜像](https://www.codewithgpu.com/i/honwee/mynah/Mynah) 开一台 24GB 显卡实例，执行 `~/mynah/mynahctl start`，再开 SSH 隧道即可，详见[云镜像](https://honwee.github.io/mynah/zh/guide/cloud-images)。

## 硬件要求

**2D 视频的硬件档位**（数字均在 RTX 4090 上实测，单 worker 稳态显存；控制台会按你的显卡重新算容量）：

| 档位 | 形象引擎 | 显存 | 能跑的卡 |
|---|---|---|---|
| **最省** | wav2lipLS ≈ **2 GB** + 语音识别 1.4 GB，EdgeTTS 不占 | ≈ 3.5 GB | 任意 6 GB 显卡（RTX 2060 / 3050 / 4060 级） |
| 画质 | FlashHead ≈ 6.6 GB *或* MuseTalk 1.5 ≈ 7.7 GB，+ 语音识别 | ≈ 8–9 GB | 12 GB 显卡（RTX 3060 12G / 4070），一路实时会话 |
| 并发池 | 2 × MuseTalk + 语音识别 | ≈ 17 GB | 24 GB 显卡（3090 / 4090），2 路视频并发 |
| **本机没有显卡** | 远端形象 worker + 云端 LLM/TTS | 本机为 0 | 笔记本 / 云主机只跑 `cored` 和控制台 |

使用 wav2lipLS 时保留 `FACE_SIZE=256`，[安装脚本](deploy/compose/README.md#alternative-avatar-engine-wav2lipls-opt-in-profile)会下载公开权重 [wav2lipls-256.pth](https://github.com/honwee/mynah/releases/download/v0.1.0/wav2lipls-256.pth)。
worker 会根据权重切换到 **192px** 并输出警告。需另备已烘焙的形象，人脸裁剪图可用 192px 或 256px，后者会在内存中缩小。
**384** 版权重在社区群发放，也可发邮件至 mynah@au56.com 索取。

- **TTS**：默认 EdgeTTS 不占显卡；Qwen3-TTS（经 vLLM-omni）多占约 3 GB，支持音色克隆。
- **网络 / 镜像**：默认按国内网络配置，模型从 `HF_ENDPOINT=https://hf-mirror.com` 下载，语音识别走 ModelScope。在海外请设 `HF_ENDPOINT=https://huggingface.co`（每个脚本都可单独覆盖）。
- **主机**：Docker 25+ / Compose v2，NVIDIA 驱动 + `nvidia-container-toolkit`（CDI）。没有 Docker（AutoDL / UCloud 这类容器）？见 `deploy/cloud/`。

## 容量与扩展

**每路视频会话独占一个形象 worker**，待机时也不释放。管理后台的数字人调试台与访客共用同一个池。`cored` 按形象所需的引擎选择空闲 worker，未指定引擎时可选任意空闲 worker。没有可用的匹配 worker 时，访客 offer 返回 HTTP 503。

配置 worker 池有两种方式，二选一。使用固定列表（如 `--worker 127.0.0.1:9414,127.0.0.1:9415`）时，`cored` 启动时会等待每个 worker 就绪。使用动态池（如 `--worker-pool 127.0.0.1:9414-9419`）时，可空池启动，运行中会自动探测 worker 的加入和退出。

**视频和纯音频频道**都受各自的 `max_concurrent` 限制（满额时返回 HTTP 429）。只有已启用的视频频道计入引擎池总配额和各引擎配额。[纯音频频道](docs/zh/guide/channels.md)在没有形象 worker 的情况下也能为 VRM 提供实时语音回复，仍需 `cored`、PostgreSQL 和语音服务。按 IP 限流（`--visitor-rate-limit`）独立生效。开放公网访问前请先读 [SECURITY.md](SECURITY.md)。

## 架构

<img src="assets/diagrams/architecture-layers.png" alt="Mynah 架构：客户端、实时核心、大脑 / 本能 / 引擎、控制面、存储和 GPU worker" width="820">

每两层之间只有一个契约（完整说明见[文档 → 架构](https://honwee.github.io/mynah/zh/guide/architecture)）：

```
            Browser (WebRTC: video+audio, DataChannel)
                 │  /offer  /human  /interrupt_talk
                 ▼
   ┌─────────────────────────────┐        ┌──────────────────────────────┐
   │  cored  (Go realtime core)  │  gRPC  │  Python workers              │
   │  WebRTC ⇄ session ⇄ pacing  │◀──────▶│  • avatar  (FlashHead/…)     │
   │  TTS · LLM · RAG · turn FSM │ stream │  • asr     (SenseVoice)      │
   └──────────────┬──────────────┘        │  • turn    (Smart Turn, audio)│
                  │ same process (--db)   └──────────────────────────────┘
                  ▼
   ┌─────────────────────────────┐        host-native (OpenAI-compatible):
   │  control plane (admin API)  │            TTS · ollama LLM · Postgres
   │  config · KB/RAG · channels │
   └─────────────────────────────┘
```

| 模块 | 包 | 作用 |
|---|---|---|
| 实时核心 | `internal/session`、`internal/rtc`、`internal/mediaenc` | WebRTC 连接、gRPC 流节奏控制、VP8/H.264/Opus 编码、轮次状态机 |
| 数据面 | `internal/signaling` | 访客 HTTP：`/offer`、`/human`、`/interrupt_talk`、频道 |
| 控制面 | `internal/control`、`internal/store`、`internal/channel` | 管理 API、配置热生效、知识库/RAG、可发布频道（需要 `--db`） |
| 大脑 | `internal/llm` + `internal/tts`（本地）、`internal/qwenrt`（Qwen 实时）、`internal/pipecatrt`（Pipecat bot） | 三种可互换的对话大脑，对外是同一套事件接口 |
| 本能层 | `internal/instinct` | 系统一：规则或 Jev 在大脑说话时挑选动作片段，有闸门、有节奏、可降级 |
| 提供方 | `internal/rag`、`internal/asrclient`、`internal/turnclient`、`internal/engineclient` | 可插拔的 RAG / ASR / 轮次 / 形象客户端 |
| 功能扩展 | `internal/{training,voiceclone,motion,avatarbake,rerank}` | 形象训练、声音克隆、动作骨架、待机与动作烘焙、RAG 精排 |
| 形象 | `internal/avatarcatalog`、`workers/avatar/halfbody.py` | 内置预设（含 FlashHead 半身贴回）、每个形象的待机/动作素材 |
| 组装接缝 | `core/` | 组合构建用的接口（`AuthProvider`、`Reranker`、`AdminExtension` 等） |
| 组装 / 入口 | `app/`、`cmd/cored` | 参数解析、装配、`app.Main(app.Options{...})` |
| Workers | `workers/{avatar,asr,turn,avatartrain,rerank}` | 实现 gRPC/HTTP 契约的 Python 推理引擎 |
| 契约 | `proto/{avatarengine,turn,asr}/v1` | gRPC 服务定义（生成到 `gen/`） |

## 性能

公开演示机实测：单张 RTX 4090，Qwen 实时大脑，两个引擎 worker 在线，2026-10-11。由 cored 回放烘焙好的待机循环，可以省去轮次间的形象推理。

| 指标 | MuseTalk 1.5（512） | FlashHead 半身（720×1280） |
|---|---|---|
| 判停 → 首包回复音频（云端大脑） | 1–170 ms | 1–170 ms |
| 判停 → 引擎输出第一段口型音频 | 0.40–0.72 s | 0.86–1.15 s |
| 引擎：音频到达 → 首帧（其中计算） | 0.32–0.55 s（0.24–0.48 s） | 0.79–0.90 s（0.62–0.76 s） |
| 本地大脑（LLM + EdgeTTS）：请求 → 首包音频 / 首帧 | 0.37–0.52 s / 0.73–1.07 s | — |
| 本能层决策（Jev 经代理 / 本地规则） | 0.4–0.85 s / 0 ms | 相同 |
| 丢包恢复（访客 PLI → 关键帧） | ≤ 0.5 s | ≤ 0.5 s |
| 显存（worker 常驻） | 7.6 GB | 6.4 GB |

<img src="assets/diagrams/voice-turn.png" alt="Mynah 的一个语音轮次" width="820">

## 接入 / API

单独运行 `cored` 时，访客 API 默认监听 HTTP `:8020`，可用 `--tls-listen` 同时开启 HTTPS。开发版 Compose 的访客 HTTP/HTTPS 端口默认为 `8050`/`8455`，完整版为 `8020`/`8443`。两套 Compose 都以只读方式挂载 `tls/`，启动前请先在宿主机上[准备证书和密钥](docs/zh/guide/deploy.md)。

标准视频访客页 `/channel/{slug}` 和浏览器 SDK 的用法见[嵌入指南](docs/zh/guide/embed.md)。频道路由需要 `--db`。

| 请求 | JSON 请求体 | 作用 |
|---|---|---|
| `POST /offer` | `{"sdp":"…","type":"offer"}` | 直接建立 WebRTC 会话 |
| `POST /channel/offer` | `{"sdp":"…","type":"offer","slug":"sales","token":"…"}` | 加入已发布的频道。仅令牌模式需要传入频道准入密钥 `token` |
| `GET /channel/{slug}/config` | — | 读取公开展示配置，含 `audio_only` |

两种 offer 和配置查询成功时都直接返回**顶层 JSON**。开启 `--require-session-token` 后，两种 offer 的应答格式如下。

```json
{"sdp":"…","type":"answer","sessionid":"100001","session_token":"…"}
```

该开关默认关闭，应答中没有 `session_token`，控制请求只需用 `sessionid` 标识会话。开启后，调用下列**五个控制接口**时必须在 JSON 请求体中同时传入这两个字段，凭据缺失或无效时返回 HTTP 401。频道 `token` 和管理员 JWT 都不能代替 `session_token`。

| 控制接口（POST） | 其他字段和作用 |
|---|---|
| `/human` | `text`、`type`（`echo` 朗读原文，`chat` 向对话大脑提问）、可选的 `interrupt` |
| `/interrupt_talk` | 无。打断当前回合 |
| `/is_speaking` | 无。读取 `data` 中的布尔值 |
| `/action` | `action`，例如视频形象已配置的 `"wave"` 动作 |
| `/set_audiotype` | 无。兼容占位接口，未开启会话令牌校验时接受空请求体 |

例如，开启校验后，向 `/human` 提交 `{"sessionid":"100001","session_token":"…","type":"echo","text":"你好"}`。控制接口用 JSON 封装结果。本次调用成功时返回 `{"code":0,"data":null}`，业务错误格式为 `{"code":-1,"msg":"…"}`。

用 `--db` 开启[管理 API](docs/api/admin-api.md) 后，使用管理员 Bearer 令牌鉴权。通过 `PATCH /api/v1/channels/{id}` 更换视频频道的形象前，先确认 `GET /api/v1/features` 返回的 `data.features.channel_avatar_edit` 为 `true`，否则 PATCH 会忽略 `avatar`。已启用的频道切换引擎时会检查配额。提交 `{"avatar":""}` 可解除绑定，跟随全局选择。变更只对新会话生效。

### 可插拔引擎（gRPC worker 契约）

每类 worker 只实现一个流式契约，所以实现可以替换：

- **`AvatarEngine`**（`proto/avatarengine/v1`）：`Session(stream ClientFrame) → stream ServerFrame`，送入音频块，返回编码好的音视频帧，另有 `Interrupt` / `Ready` / `Stats`。FlashHead 和 wav2lipLS 都实现了它。
- **`AsrEngine`**（`proto/asr/v1`）：送入音频包，返回 `VadEvent` + `Transcript`（以及供轮次检测用的整句音频 `UtteranceAudio`）。
- **`TurnDetector`**（`proto/turn/v1`）：`Predict(audio_pcm) → {eot_prob, end_of_turn}`。参考实现是仓库内置的 **Smart Turn v3.2**（Pipecat，BSD-2）。

TTS 和 LLM 走 **OpenAI 兼容 HTTP**（`/v1/audio/speech`、`/v1/chat/completions`），任何兼容的服务或云端接口都能通过配置 / `.env` 直接替换。

#### Adaption（可选）

在「配置中心 → 对话模型」选择 **Adaption**（`adaption`），默认接入方式仍为 `openai`。请用自己的 Adaption 账号获取密钥，设置为 `cored` 进程的环境变量 `ADAPTION_API_KEY`。容器部署时要把该变量传给服务。建议将 `api_key` 留空，填入的值会优先于环境变量。`base_url` 和 `model` 留空时分别使用 `https://api.prod.adaptionlabs.ai/api/v1` 和 `glm-5.3-flash`。只使用可信的自定义地址。通过[管理 API](docs/api/admin-api.md) 的 PUT 部分更新切换时，请显式清空这三个字段，以免沿用原服务的配置。

Mynah 对 Adaption 固定使用 `reasoning_effort="low"`，为推理和回复合计预留至少 1024 个 token。可在管理配置中调高 `llm.max_tokens`，仅对 Adaption 生效。系统只朗读回复正文。抽测中，短回复耗时约 1.2–4.5 秒。SSE 流式回复（`llm.stream`）仅通过模拟服务测试，首个 token 的延迟和实时语音表现尚未验证。请先查阅 Adaption 套餐条款，关于免费套餐限制输出或导出的说法尚未证实。

## 商用与许可

Mynah 自身代码采用 **Apache-2.0**（[LICENSE](LICENSE)）。**默认附带的形象引擎可以商用**：FlashHead 是 Apache-2.0，wav2lipLS 用的是自训权重，唯一不可商用的引擎（经典 Rudrabha Wav2Lip）已经移除。各组件的来源、注意事项以及部署前要自己确认的两点，见 **[LICENSING.md](LICENSING.md)**。

## 仓库结构

```
app/            组装 + 启动参数（app.Main 接缝）
cmd/cored/      程序入口（注册完整功能集）
core/           组装接口（在这里组合更精简的构建）
internal/       实时核心、信令、控制面、各类提供方、功能扩展
proto/  gen/    gRPC 契约 + 生成代码
web/            访客组件（web/user）+ 管理控制台（web/admin）
workers/        Python 引擎（avatar / asr / turn / avatartrain / rerank）
deploy/compose/ docker-compose 开发/生产栈（含 README）
deploy/setup/   首次运行引导（helper.py + 脚本）
tools/probes/   无界面验收探针（不随发布）
docs/           API 契约、合规指南
```

## 合规提醒

形象训练/声音克隆接口**强制 consent 授权字段**。克隆真人形象/声音属于
"深度合成",在中国大陆等司法辖区受专门监管——部署前请读
[docs/compliance.md](docs/compliance.md)。

## 商业支持

引擎永久免费(Apache-2.0)。需要生产落地帮助的团队,我们提供付费服务:
部署与调优、定制形象/音色、集成开发、托管运行。邮件 **mynah@au56.com**，
或在 issue 区加 `commercial` 标签。

## 更多

完整文档见 https://honwee.github.io/mynah/zh/ ；英文版 README 见 [README.md](README.md)；
安全部署见 [SECURITY.md](SECURITY.md)；贡献指南见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 致谢

感谢 [LINUX DO](https://linux.do) 社区佬友们的反馈与支持。
