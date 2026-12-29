---
title: 发布频道
---

# 发布频道

发布频道时，系统会保存一份控制台配置快照。控制台创建的是视频频道，访客页地址为 `/channel/<slug>`。要在浏览器中渲染形象，请通过管理 API 发布[纯音频频道](#audio-only)。

<img src="/screens/publish.png" alt="发布管理页" style="border:1px solid #e5e7eb;border-radius:8px">


<img src="/screens/visitor-start.jpg" alt="访客点「开始对话」前看到的页面" style="border:1px solid #e5e7eb;border-radius:8px">


## 一分钟发布

1. 配置形象、音色、模型、人设、知识库和大脑模式。
2. 打开**发布管理 → 发布当前配置**，填写链接标识 slug 和显示名称。
3. 选择**公开链接**或**令牌链接**。令牌链接带有 `?k=<token>`，可随时轮换令牌。还可以按域名或 IP 网段（CIDR）限制访问。
4. 设置并发上限。已启用的视频频道占用 worker 池的总配额。形象绑定特定引擎时，还要占用该引擎的配额。
5. 发布。复制分享链接。

## 纯音频频道 {#audio-only}

[VRM 实时频道实验室](./quickstart#live)在浏览器中渲染形象。实时语音回复仍需 cored、PostgreSQL 和语音服务。纯音频会话无需形象 worker，也不占用 worker 配额。

1. 以管理员身份调用 `POST /api/v1/channels`，提交 `name`、`slug` 和 `"audio_only":true`（默认 `false`）。PATCH 和重新发布都会保留原模式。要切换模式，请用新的 slug 创建频道。
2. 用 `--web web/vrm-demo` 让 cored 托管实验室。公开频道（默认）在访客端打开 `/?slug=<slug>`。若指定了 `"access_mode":"token"`，请使用 `/?slug=<slug>&k=<access_token>`，其中 `k` 是频道访问令牌。请勿把管理员令牌或会话凭据放入 URL。

控制台生成的分享链接仍指向 `/channel/<slug>`。实验室目录不包含这个页面。`web/user` 里的标准访客页和当前 SDK 都会请求视频，纯音频频道会拒绝这类 offer，返回 HTTP 400。

[自定义客户端](./embed#第-3-层-裸-http)调用 `POST /channel/offer` 时需传入 `slug`，令牌频道还要在 `token` 字段中传入频道访问令牌。SDP 必须有且仅有一个能接收 Opus 的有效音频段（`recvonly` 或 `sendrecv`），不能包含视频段，可以附带一个 WebRTC 数据通道。服务端只协商 Opus。域名和 CIDR 限制、`max_concurrent` 并发上限（默认 1）仍然生效。

## 什么被冻结，什么是实时的

| 发布时冻结（快照） | 实时配置与内容 |
|---|---|
| 模型、人设、流式 | 品牌名、logo、背景图、主题色 |
| TTS 音色（Qwen 大脑模式下是云端音色） | 描述、推荐问题 |
| 大脑模式、视频频道的形象绑定 | 启用 / 停用、访问令牌 |
| RAG 参数 | 知识库*内容* |

**重新发布**会更新模型、音色、大脑和 RAG 设置，并将版本号加一。除非在重新发布请求中显式传入 `avatar`，否则会保留视频频道的形象绑定。进行中的会话继续使用原快照。

### 修改视频频道的形象

新建频道时形象留空，会固定发布时的全局形象。要单独修改形象而无需重新发布，请在启动 cored 时加上 `--allow-channel-avatar-edit`（默认关闭）。仅当 `GET /api/v1/features` 返回的 `data.features.channel_avatar_edit` 为 `true` 时，**频道设置**才显示形象选择器。否则 `PATCH /api/v1/channels/{id}` 会忽略 `avatar`。

修改形象只影响新会话。可以选择其他形象，也可以选**跟随全局设置**（`{"avatar":""}`）解除绑定。解除后，每个新会话使用接入时的全局形象。

开启形象编辑后，启用视频频道、为已启用的频道提高并发上限或切换引擎时，服务端会检查目标引擎和整个池的容量。切换引擎时，即使调低并发上限，也可能超出配额（HTTP 409）。

## 品牌与背景

- **品牌名 / logo** 替换顶栏的 Mynah 标。logo 留空则显示内置标。
- **背景图**会开启视频访客页的绿幕抠像。浏览器使用对话调试页保存的全局 `avatar.chroma` 参数，将绿色背景替换为指定图片。留空则显示原始视频。
- 仓库自带一张中性的预设背景 `/assets/bg/studio.jpg`，想马上用就填它。

## 容量与礼貌

频道达到并发上限时，`/channel/offer` 返回 HTTP 429。视频频道没有匹配的空闲 worker 时返回 HTTP 503。默认还会按 IP 对 offer 和访客控制请求限流（`--visitor-rate-limit`）。

## 给接入方

- 视频频道可以通过 `<iframe>` 嵌入访客页，也可以用 [SDK](./embed)，传同样的 slug 和可选的频道访问令牌。
- 域名限制检查 offer 请求的 `Origin` 主机名，取不到时再检查 `Referer`。CIDR 限制检查连接到 cored 的 IP 地址。
- 公开接口 `GET /channel/<slug>/config` 返回 `audio_only`、品牌、动作和抠像参数，不返回频道访问令牌和系统提示词。

## API

`POST /api/v1/channels` 发布，`PATCH /api/v1/channels/{id}` 改实时字段，`POST …/republish`，`POST …/rotate-token`，`DELETE`。详见[管理 API](/api/admin-api)。
