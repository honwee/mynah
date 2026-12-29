---
title: Docker Compose 部署
---

# Docker Compose 部署

## 选择运行模式

| 页面 | 运行条件 | 预期效果 |
|---|---|---|
| 2D 视频（`web/user`） | cored、**本机或远程数字人 worker** 和 TTS。直接走 `/offer` 时可不接 PostgreSQL。 | 浏览器收到音画同步的视频和声音。 |
| 浏览器本地预览 VRM（`web/vrm-demo`） | 静态文件服务器和支持 WebGL 2 的浏览器。无需 cored、worker 或数据库。 | 点击 **Play demo**，Pip 的嘴随本地音频开合。 |
| VRM 实时语音（`web/vrm-demo`） | cored、装有 pgvector 的 PostgreSQL、TTS 和已发布的 `audio_only` 频道。无需数字人 worker。 | 点击 **Connect** 和 **Speak**，浏览器接收一路 WebRTC 音频，在本地渲染形象，不上传麦克风音频或视频。 |

开发栈 `deploy/compose/docker-compose.yml` 和生产栈 `deploy/compose/docker-compose.full.yml` 默认都提供 `web/user` 页面。各模式的前置条件、频道发布步骤及测试方法见[快速开始](./quickstart)。

## 用开发栈运行 2D 视频

在 Linux 主机上安装 Git、Docker Compose v2、Bash 和 OpenSSL 1.1.1 或更新版本，从仓库根目录执行以下命令。运行本机数字人 worker 还需要 NVIDIA 显卡并配置 CDI。两套 Compose 都使用宿主机网络，请选择空闲端口。

```bash
cd deploy/compose
test -f .env || cp .env.example .env
# 先编辑 .env 再继续
bash init-dev-tls.sh
```

脚本在宿主机的仓库根目录下生成 `tls/cored.crt` 和 `tls/cored.key`，用于通过 `localhost` 或 `127.0.0.1` 在本机测试。有效的证书和密钥会复用。缺少其中一个文件或校验失败时，脚本会停止并保留原文件。两套 Compose 都以只读方式挂载 `tls/`。从其他主机访问时请参阅 [TLS](#tls)。

在 `deploy/compose` 下**选择一种**启动方式。安装脚本加 `--compose` 后按字面值读取 `.env` 中的模型设置。请填写绝对路径，检查是否有已导出的同名环境变量优先于文件生效，并保留 Compose 解析时需要的其他必填路径。

- **FlashHead**（默认）。将 `FLASHHEAD_DIR` 设为可写的绝对路径，`FLASHHEAD_GPU` 设为 CDI 显卡编号（单卡通常为 `0`），填写 `AVATAR_ADDR=127.0.0.1:9421`。脚本下载引擎和权重，仓库已附带默认肖像。

  ```bash
  bash setup-flashhead.sh --compose
  docker compose up -d --build cored flashhead
  ```

- **wav2lipLS**。设置 `AVATAR_GPU`、`PL_MODELS_DIR` 和 `AVATAR_ADDR=127.0.0.1:9420`。将可信的已烘焙形象放在 `$PL_MODELS_DIR/avatars/personalive-default/` 下，或设置 `DEFAULT_AVATAR_URL`。安装脚本会通过 `wav2lipls` profile 启动 `avatar` 服务。

  ```bash
  bash ../setup/wav2lipls.sh --compose
  docker compose up -d --build cored
  ```

- **远程数字人 worker**。将 `AVATAR_ADDR` 设为已运行的 worker 的内网地址和端口（`host:port`）。本机可跳过模型安装，只启动 cored 及其依赖。

  ```bash
  docker compose up -d --build cored
  ```

以上三种方式启动 cored 时都会启动 `turn`（轮次检测）和 `tts-edge`（只用 CPU，需联网）。**开发栈不提供 ASR、LLM、数据库或管理控制台**。使用聊天功能需配置 `LLM_URL`、`LLM_MODEL`，必要时填写 `LLM_KEY`。语音输入还需将 `ASR_ADDR` 指向可用的 ASR worker。轮次检测本身无法识别语音。

```bash
docker compose ps
docker compose logs -f cored
```

等日志出现 `worker <address> healthy` 和 `cored listening`。持续重试说明 worker 还在预热或无法连接。在本机打开 [HTTP 页面](http://127.0.0.1:8050/) 或 [HTTPS 页面](https://localhost:8455/)（自签证书）。关闭**语音对话**，点击**开始连接**，选择 **Echo 复读**，再点击**发送**。应能看到会话 ID，听到数字人朗读原文并看到相应口型。这项测试无需 ASR 或 LLM。

## 不启动数字人 worker 的 VRM 模式

以下两种方式均从仓库根目录运行。**本地预览**只需启动静态服务器，然后用能访问 jsDelivr 的浏览器打开[预览页](http://127.0.0.1:8000/)。

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

**实时语音**需要 Go 1.26 和可用的 TTS 服务。将专用数据库的 DSN 存入 `DATABASE_URL`。cored 启动时会清空频道的在线会话记录，请勿与运行中的其他 cored 实例共用数据库。以下示例使用默认端口上的 EdgeTTS。

```bash
go run ./cmd/cored --listen 127.0.0.1:8020 --db "${DATABASE_URL:?set DATABASE_URL}" \
  --tts http://127.0.0.1:8091 --voice zh-CN-XiaoxiaoNeural \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --stun= --ice-tcp 127.0.0.1:8444
```

选择一段空闲端口。使用 `--worker-pool` 可在引擎池为空时启动，指定固定的 `--worker` 则会等待 worker 就绪。按[快速开始](./quickstart)的步骤，通过 `127.0.0.1:9080` 的管理 API 创建带有 `"audio_only": true` 的频道。使用示例中的 slug 时，打开[实时页面](http://127.0.0.1:8020/?slug=avatar-lab)。频道模式在首次发布时确定。普通视频频道及直接调用 `/offer` 的会话仍需数字人 worker。

## 生产启动

完整栈提供 2D 视频和管理控制台。从仓库根目录开始。

```bash
cd deploy/compose
test -f .env.prod || cp .env.prod.example .env.prod
```

启动前替换示例路径并填写密钥。即使只启动部分服务，完整栈也需要 `QWEN_RT_URL`、`QWEN_RT_KEY`、`POSTGRES_PASSWORD`、`IDLE_IVF` 和 `ACTIONS`。准备好相应的待机和动作片段、证书、MuseTalk 仓库、模型、已烘焙形象、ASR 模型缓存及宿主机目录。示例中的本地对话使用宿主机提供的 LLM。请保护挂载到 cored 的 Docker 套接字，获得它的访问权限就能控制宿主机。

| 配置项 | 用途 |
|---|---|
| `MATERIAL_ROOT`、`MUSETALK_*`、`POOL_WORKERS_DIR`、`POOL_GEN_DIR` | 引擎素材在容器内应能通过宿主机绝对路径访问。引擎池的两个源码目录分别指向仓库的 `workers/` 和 `gen/`。 |
| `MUSETALK_GPU`、`ASR_GPU`、`CORED_GPUS` | 选择 CDI 设备。cored 默认使用 `all` 以统计所有 GPU 的容量。 |
| `CORED_HTTP_PORT`、`CORED_TLS_PORT`、`ADMIN_TLS_PORT` | 访客 HTTP、访客 HTTPS 和管理 HTTPS 端口。生产默认值依次为 8020、8443、9443。 |
| `WORKER_POOL`、`ASR_ADDR`、`TTS_URL`、`VOICE` | cored 探测引擎池端口范围，按指定地址连接 ASR 和语音合成服务。请选择对应服务支持的音色。 |
| `POSTGRES_*` | 完整栈用这些变量拼出指向 `127.0.0.1` 的 `--db`。使用远程数据库时需修改 cored 的 `--db` 参数。单独设置 `PL_DB_DSN` 不生效。 |

可以使用现有的 PostgreSQL（需带 pgvector），也可以通过 `db` profile **新建**实例。已有实例时跳过第一条命令。切勿让两个 PostgreSQL 实例共用一个数据目录。

```bash
docker compose --env-file .env.prod -f docker-compose.full.yml --profile db up -d --wait postgres
docker compose --env-file .env.prod -f docker-compose.full.yml up -d --build cored musetalk asr tts-edge
docker compose --env-file .env.prod -f docker-compose.full.yml ps
docker compose --env-file .env.prod -f docker-compose.full.yml logs cored
```

以上命令只启动一个 MuseTalk worker。完整栈不指定服务直接 `up` 时，还会启动 `musetalk2` 和 `avatartrain`（需要 FlashHead 基础镜像）。Qwen3-TTS 使用 `qwen-tts` profile，默认端口与 EdgeTTS 相同。Redis 为可选服务，cored 目前没有使用它。

日志中应出现 `store: connected, schema up to date` 和 `admin HTTPS on`。通过管理网络访问 `https://<host>:9443/`。新数据库的初始密码只在 `initial admin` 日志中打印一次。请妥善保管日志，登录后立即改密。在控制台确认 worker 可用，再测试 `https://<host>:8443/`。引擎池为空时管理界面仍可用，视频会话请求则返回 HTTP 503。

也可以在宿主机上用管理员令牌查看各组件的状态。控制台保存的 LLM 和 TTS 配置优先于启动参数，启动参数优先于内置默认值。

```bash
curl -fsS http://127.0.0.1:9080/api/v1/health -H "Authorization: Bearer $ADMIN_TOKEN"
```

## 可选的安全设置

### 限制对 worker 的访问

单机部署时，在 `.env` 或 `.env.prod` 中设置 `MYNAH_WORKER_BIND=127.0.0.1`。只填写 IPv4 或 IPv6 地址，不加方括号或端口。未设置或留空时，FlashHead、MuseTalk、wav2lipLS、ASR 和轮次检测的 gRPC 服务监听 `[::]`，EdgeTTS 的 HTTP 服务监听 `0.0.0.0`。ASR 的辅助 HTTP 接口和 `avatartrain` 独立配置，默认监听回环地址。

这些推理端口不验证调用方身份。跨主机部署时，请让远程 worker 监听内网 IP，并用防火墙限制为仅允许 cored 访问。两套 Compose 都会将变量传给支持它的 worker 和 cored，cored 再传给引擎池中新建的 worker。修改后请重新创建 cored 和受影响的 worker，包括已存在的动态 worker。cored 自身的监听地址和连接目标保持不变，请按需检查 `AVATAR_ADDR`、`WORKER_POOL`、`ASR_ADDR`、`TURN_ADDR` 和 `TTS_URL`。

### 要求访客提供会话令牌

先升级客户端，再给 cored 加上 `--require-session-token`。使用 Compose 时，在现有 `cored.command` 列表末尾追加 `- --require-session-token`，再重新创建 cored。该开关默认关闭，此时任何知道有效会话 ID 的人都可控制该会话。

启用后，`/offer` 和 `/channel/offer` 成功时会一并返回 `session_token` 和 `sessionid`，纯音频频道也一样。调用 `/human`、`/interrupt_talk`、`/is_speaking`、`/action` 和 `/set_audiotype` 时，将两个字段都放入 JSON 请求体。凭证缺失、无效或已过期时返回 HTTP 401。请使用 HTTPS，只在内存中保存会话令牌，断开连接或协商失败后立即丢弃，避免写入 URL 或日志。

频道仍按自己的访问规则及可选的频道 `token` 验证访客。频道令牌不能授权会话控制操作。原始 `/offer` 仍然开放。若只对外提供已发布的频道，请在网关限制该接口。

### 限制 MuseTalk 烘焙路径

在 `.env.prod` 中将 `MYNAH_MUSETALK_BAKE_ROOT` 设为已存在的专用目录的绝对路径，通常填写与 `AVATAR_BAKES_DIR` 相同的值。未设置或留空时，默认不限制烘焙路径。使用规范路径，与其他挂载点区分开，不可包含冒号或 `..`，也不可设为 `/`。形象库目录可与根目录相同，也可位于其下。每个形象（包括启动时的 `MUSETALK_AVATAR_DIR`）解析后都必须位于根目录的子目录中。上传文件和临时数据另存于 `AVATAR_BAKE_WORK_DIR`。

完整栈在容器内挂载相同的绝对路径，推理 worker 只读，cored 可读写。cored 将配置传给新建的 MuseTalk worker 和一次性烘焙任务，后者需要写权限。独立运行的烘焙任务也应使用相同设置。变更后请重新创建 cored 和已有的全部 MuseTalk worker，包括动态创建的实例。

输出位置请用真实目录。路径检查会拒绝越界路径，烘焙程序还会拒绝根目录下指向绝对路径的符号链接。只向可信的发布者授予写权限。路径检查无法保证不可信的 pickle 文件安全，也无法阻止并发写入者替换文件。

## TLS

通过局域网或公网访问时，在启动 cored 前将匹配实际主机名的可信证书放入仓库的 `tls/` 目录。相对于 `/app` 设置 `CORED_TLS_CERT` 和 `CORED_TLS_KEY`，生产默认值为 `tls/server.fullchain.crt` 和 `tls/server.key`。两个 HTTPS 端口共用这对证书和密钥。以下示例使用 acme.sh 和 DNS 验证。

```bash
acme.sh --issue --dns dns_cf -d your.domain --keylength ec-256
acme.sh --install-cert -d your.domain --ecc \
  --fullchain-file /path/to/mynah/tls/server.fullchain.crt \
  --key-file       /path/to/mynah/tls/server.key \
  --reloadcmd "docker restart mynah-cored"
```

证书在启动时读取。重启 cored 会断开正在进行的会话。浏览器采集麦克风需要安全来源。

## 显卡与引擎池

每个数字人 worker 同时只服务一路视频会话。控制台的「本地服务」页按 GPU 显示容量，并可调整引擎池组成（`POST /api/v1/avatar/pool`）。显存实测值见[硬件](./hardware)。

## 升级

在 `deploy/compose` 下更新代码、重新构建并创建 cored 容器。数据库迁移在启动时自动执行。

```bash
git pull
docker compose --env-file .env.prod -f docker-compose.full.yml up -d --build --force-recreate cored
```

## 备份

使用 `pg_dump` 备份 PostgreSQL。另行归档已配置的形象目录、待机和动作素材，以及其他在本地生成的训练产物。

## 端口与防火墙

| 生产默认端口 | 访问范围 |
|---|---|
| 8443 | 访客 HTTPS 和 WebRTC 信令 |
| 9443 | 管理 HTTPS，仅限 VPN 或管理员 IP 白名单 |
| 8020、9080 | 访客和管理 HTTP，不对公网开放 |
| 8091、94xx、5432 | 语音服务、worker 和数据库，不对公网开放 |

除了信令，WebRTC 媒体还需要可用的 ICE 连接。默认使用 UDP 主机候选地址和公共 STUN。`turn` 服务负责检测对话轮次，不提供 WebRTC TURN 中继。
