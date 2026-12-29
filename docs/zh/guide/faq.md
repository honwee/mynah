---
title: 常见问题
---

# 常见问题

## 跑起来

**页面说麦克风不可用。** 浏览器只在安全来源下给麦克风。用 HTTPS 端口（8443 / 8455），接受自签证书或装正式证书（[部署 → TLS](./deploy#tls)）。本地测试时 `http://127.0.0.1` 也算安全来源。

**「数字人正忙」/ "all avatars busy"（HTTP 503）。** 当前没有引擎匹配的空闲形象 worker 可以接入这路视频会话。先确认所需引擎正在运行。可以等其他会话结束，或在「本地服务 → 引擎池组合」给该引擎增加 worker。对话调试页和访客共用同一个池。

**管理员密码在哪？** 数据库首次初始化时在 cored 日志里打印一次：`docker compose logs cored | grep "initial admin"`。首次登录必须改。

**`docker compose up` 停下来点名一个变量。** `.env` 里的文件路径故意没有默认值。把它指到宿主机上一个真实目录。

**容器里看不到显卡。** 启用 CDI：`sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml`，增减显卡后重跑。

**EdgeTTS 不出声 / 报错。** 它需要能访问微软的外网。内网隔离环境请用本地 [Qwen3-TTS](./tts)。

**模型下载慢或被墙。** 默认走国内镜像（`HF_ENDPOINT=https://hf-mirror.com`、ModelScope）。海外设 `HF_ENDPOINT=https://huggingface.co`。

## 用起来

**同时能几个人聊？** 每个频道最多同时接入 `max_concurrent` 路会话。每路视频会话还需要一个引擎匹配的[形象 worker](./hardware)。[纯音频频道](./channels#audio-only)不占 worker 配额。两种模式达到频道并发上限时都会返回 HTTP 429（`channel at capacity`）。

**服务器没有显卡能跑吗？** [VRM 本地预览](./quickstart#preview)在浏览器中运行，无需 cored。[VRM 实时频道](./quickstart#live)需要 cored、PostgreSQL 和语音服务，形象 worker 池可以为空。视频模式下，可在开发版 Compose 中把 `AVATAR_ADDR` 指向[远程 worker](./quickstart#路线-c-无显卡)。

**怎么把公司资料喂给它？** 把 `.txt` / `.md` 传进[知识库](./knowledge)并打开 RAG。它按你的文档回答；仍可能答错，用「检索测试」多试，人设里把边界写清楚。

**手机上能用吗？** 手机浏览器直接用，不装 App。首次使用会请求麦克风权限。

**能放进我自己的网站吗？** 视频频道可[嵌入访客页或使用 SDK](./embed)，也可用 SDK 提供的自定义元素。访客页和 SDK 都会请求视频。[纯音频频道](./channels#audio-only)请用 VRM 实验室或自定义 WebRTC 客户端。

**会做动作吗？** 视频频道的访客页会为可用的烘焙动作显示按钮。自定义客户端调用 `POST /action` 时需带上 `action` 和 `sessionid`，若已签发 `session_token`，也要一并提交。SDK 没有直接触发动作的方法。纯音频会话没有服务端动作片段。

**能打断它吗？** 启用语音输入后可以开口打断。使用 SDK 时调用 `interrupt()`。VRM 实验室的实时频道只接收音频，请点击 **Interrupt** 按钮打断。

## 许可与商业

**真的可以免费商用？** 代码 Apache-2.0。默认引擎按可商用许可挑选（FlashHead Apache-2.0、MuseTalk MIT、自训 wav2lipLS；InsightFace 换成了 MediaPipe）。不可商用的组件已移除。见 LICENSING.md。

**有水印或使用上报吗？** 没有。

**能训练真人形象吗？** 要本人授权。控制台会要求确认，政策见[合规](/compliance)。

**项目靠什么赚钱？** 部署交付、形象制作、知识库接入和支持服务。代码保持开源；维护者明天消失，东西还在你手里。

**和 LiveTalking 什么关系？** LiveTalking 是很好的引擎框架，Mynah 作者曾与其作者合作 OEM 项目。Mynah 开源的是通常在引擎之上的那一层：控制台、频道、知识库、并发、引擎池。不同层，不冲突。
