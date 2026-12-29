---
title: 快速开始
---

# 快速开始

根据浏览器里想看到的效果选择一种模式。只有 2D 访客页需要服务端形象 worker。

| 模式 | 形象 worker | PostgreSQL | 首次验证 |
|---|---|---|---|
| [2D 访客页](#visitor) · `web/user` | 本地或远程 | 直连会话可选 | 看数字人朗读输入的文字 |
| [浏览器本地 VRM 预览](#preview) · `web/vrm-demo` | 无需 | 无需 | 看 Pip 随测试音开合嘴巴 |
| [VRM 实时频道](#live) · `web/vrm-demo` | 无需 | 必需 | 听已发布的 `audio_only` 频道朗读 |

每种模式都从仓库根目录开始操作。

```bash
git clone https://github.com/honwee/mynah.git
cd mynah
```

## 2D 访客页 {#visitor}

开发栈运行 cored、Smart Turn 轮次检测和 EdgeTTS（只用 CPU，需要外网）。形象 worker 可在本机运行，也可连接远端。访客页直接调用 `/offer`。**开发版 Compose 不配置数据库或管理控制台。** 如需发布视频频道或使用控制台，见[部署](./deploy)。

Linux 主机需安装 Bash、Git、Docker 25+、Compose v2 和 OpenSSL 1.1.1+。首次克隆后，先在**宿主机**准备开发证书，再启动 cored。

```bash
cd deploy/compose
test -f .env || cp .env.example .env
bash init-dev-tls.sh
```

脚本在仓库根目录生成 `tls/cored.crt` 和 `tls/cored.key`。cored 以只读方式挂载该目录。再次执行会复用有效的本地证书和私钥，文件不全或无效时会停止并保留原文件。使用实际域名时，请按 [TLS 配置](./deploy#tls)提供匹配的证书。

编辑 `.env`，保留所有必填路径，从下面的形象方案中选一种。单机部署可设 `MYNAH_WORKER_BIND=127.0.0.1`，仅允许本机访问推理端口。

### 本机 GPU {#路线-b-docker-compose-有显卡}

安装 NVIDIA 驱动和支持 CDI 的 NVIDIA Container Toolkit。以第 0 张卡为例，确认 Docker 能列出该设备。

```bash
sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml
docker run --rm --device nvidia.com/gpu=0 ubuntu:22.04 nvidia-smi -L
```

使用 **FlashHead** 时，设置 `FLASHHEAD_GPU=0`、`AVATAR_ADDR=127.0.0.1:9421`，并将 `FLASHHEAD_DIR` 设为可写的绝对路径。安装脚本下载引擎和权重，默认肖像已随仓库提供。

```bash
bash setup-flashhead.sh --compose
docker compose up -d --build cored flashhead
```

显存较小时可选 **wav2lipLS**。设置 `AVATAR_GPU=0`、`AVATAR_ADDR=127.0.0.1:9420`、`FACE_SIZE=256` 和绝对路径 `PL_MODELS_DIR`。准备来源可信的[已烘焙形象](https://github.com/honwee/mynah/blob/main/deploy/compose/README.md#alternative-avatar-engine-wav2lipls-opt-in-profile)，或设置 `DEFAULT_AVATAR_URL`。此时跳过上面的 FlashHead 命令，改用下方命令。安装脚本会启动形象 worker。

```bash
bash ../setup/wav2lipls.sh --compose
docker compose up -d --build cored
```

加上 `--compose` 时，非空的 shell 环境变量优先，其次取 `deploy/compose/.env` 中同名变量最后一次赋值。请直接填写绝对路径，脚本不会执行文件内容。省略该参数时，wav2lipLS 沿用 shell 环境变量和仓库内默认路径，FlashHead 下载脚本仍会读取 `.env` 中的 `FLASHHEAD_DIR`。

<a id="路径-c-没有-gpu"></a>

### 远程形象 worker {#路线-c-无显卡}

将 `AVATAR_ADDR` 设为已运行的 worker 的内网 `主机:端口`。跳过本机 GPU 配置和模型下载，只启动 cored 和它依赖的服务。

```bash
docker compose up -d --build cored
```

### 验证访客页

执行 `docker compose logs -f cored`，等待日志出现 `worker <address> healthy` 和 `cored listening`。打开[开发版 HTTPS](https://localhost:8455/)（自签证书）或[本机 HTTP](http://127.0.0.1:8050/)。

1. 关闭「语音对话」，点击「开始连接」。
2. 看到会话 ID 后，选择「Echo 复读」，输入一句话并点击「发送」。应能听到朗读，看到口型同步的视频。形象 worker 就绪后，复读只需再接入 TTS。
3. 要用「Chat LLM」，请设置 `LLM_URL`、`LLM_MODEL` 和可选的 `LLM_KEY`。麦克风对话还需要在 `ASR_ADDR`（默认 `127.0.0.1:9402`）提供语音识别服务，并在安全来源下允许浏览器使用麦克风。改动 `.env` 后重新创建 cored 容器。

可选向导 `python3 ../setup/helper.py` 在 `http://127.0.0.1:9500/` 提供 LLM、TTS 和形象配置。它**不负责安装 ASR 或初始化 TLS**。向导在本地安装的 Qwen3-TTS 与 EdgeTTS 默认占用同一端口。详见 [Compose 说明](https://github.com/honwee/mynah/blob/main/deploy/compose/README.md)。

## 浏览器本地 VRM 预览 {#preview}

准备 Python 3 和支持 WebGL 2、能访问 jsDelivr 的浏览器。无需启动 cored、下载模型或配置服务端显卡。

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

用 Chrome 或 Edge 打开[本地实验室](http://127.0.0.1:8000/)，点击 **Play demo**。Pip 会随五个测试音切换口型，在间隙闭嘴。点击 **Stop** 停止播放，用 **Load model** 加载自己的独立 VRM 文件。麦克风输入只在浏览器内驱动音量表和口型。

## VRM 实时频道 {#live}

沿用上述浏览器，准备 Go 1.26、可用的 [TTS 服务](./tts)和支持 pgvector 的独立 PostgreSQL 数据库。将其连接串写入环境变量 `DATABASE_URL`。cored 启动时会清理频道会话记录，请勿与正在运行的实例共用数据库。

如果还没有 TTS 服务，可在装有 Docker Compose v2 的 Linux 主机上仅启动 EdgeTTS。它需要访问外网。

```bash
(cd deploy/compose && MYNAH_WORKER_BIND=127.0.0.1 docker compose --env-file .env.example up -d --build tts-edge)
```

用一段空闲端口配置动态池，允许 cored 在没有形象 worker 时启动。使用固定的 `--worker` 会等待形象 worker 就绪。下例假定 EdgeTTS 运行在 8091 端口。

```bash
go run ./cmd/cored --listen 127.0.0.1:8020 --db "${DATABASE_URL:?set DATABASE_URL}" \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --tts http://127.0.0.1:8091 --voice zh-CN-XiaoxiaoNeural \
  --stun= --ice-tcp 127.0.0.1:8444
```

另开终端，调用 `127.0.0.1:9080` 上的[管理 API](/api/admin-api)。

1. 通过 `POST /api/v1/auth/login` 登录 `admin`。首次启动时，使用 cored 日志中仅显示一次的初始密码。将返回的 `data.token` 保存到 `ADMIN_TOKEN`。
2. 携带该令牌调用 `POST /api/v1/auth/password` 修改初始密码。默认情况下，原令牌仍然有效。若已开启[管理员令牌撤销](#admin-tokens)，响应中会包含 `data.reauth_required: true`。此时请用新密码重新登录，并用新返回的 `data.token` 更新 `ADMIN_TOKEN`。
3. 执行下方命令，发布仅供本机测试的公开频道。

```bash
curl -fsS http://127.0.0.1:9080/api/v1/channels \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Avatar lab","slug":"avatar-lab","audio_only":true,"max_concurrent":1,"greeting":"你好"}'
```

打开[实时实验室](http://127.0.0.1:8020/?slug=avatar-lab)，点击 **Connect**。应听到欢迎语，浏览器接收一条 WebRTC 音轨并在本地渲染口型。**Speak** 让 TTS 朗读输入的文字，**Interrupt** 可打断。页面不上传麦克风或视频，这项测试无需 LLM 或 ASR。

`audio_only` 在创建频道时确定。普通视频频道和直接调用 `/offer` 仍需形象 worker。实验室地址使用 `/?slug=…`，受保护的频道另加 `&k=VISITOR_TOKEN`。不要把管理员凭据放入访客链接。

生产 TLS、worker 访问限制、会话令牌和 MuseTalk 烘焙目录的配置见[部署](./deploy)。

### 改密时撤销管理员令牌（可选） {#admin-tokens}

在上面的 cored 启动命令中加上 `--revoke-admin-tokens-on-password-change` 即可开启（默认 `false`）。请在所有提供管理 API 的实例上统一设置此开关。管理员 JWT 的有效期为 24 小时。

**开启后，所有不含 `ver` 的令牌立即失效，管理员需重新登录。回滚时若关闭此开关，已撤销的令牌可能恢复使用，直至原定过期时间。**

| 管理员令牌或事件 | 关闭（默认） | 开启 |
|---|---|---|
| 升级前签发且不含 `ver` 的 JWT | 有效至过期 | 立即拒绝 |
| 关闭期间签发的 JWT | 有效至过期 | 立即拒绝 |
| `ver` 与账号当前版本一致 | 有效至过期 | 有效至过期 |
| `ver` 已落后于当前版本 | 有效至过期 | 拒绝 |
| 改密成功 | 保持登录 | 撤销该账号的全部旧令牌，包括本次请求使用的令牌 |
| 改密失败 | 不撤销 | 不撤销 |
| 重启 cored | 令牌有效期不变 | PostgreSQL 保留撤销状态 |
| 验证时数据库不可用 | 验证令牌无需查库 | 拒绝访问（HTTP 503） |

只有开启期间签发的 JWT 才包含账号版本号 `ver`。每次改密成功都会让版本号加一，关闭期间也一样。撤销从改密提交后的下一次鉴权起生效，已通过鉴权的请求和进行中的流不受影响。
