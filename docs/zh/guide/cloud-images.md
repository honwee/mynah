---
title: 云镜像（AutoDL / UCloud）
---

# 云镜像（AutoDL / UCloud 优云智算）

给不想装 Docker 和驱动的人：租一台 24 GB 显存的 GPU 实例，选 Mynah 镜像，跑一条命令，开一条 SSH 隧道，浏览器里和 Luna 对话。

::: tip 定位：单机体验版
镜像把全部组件装在一张卡、一台实例上，面向试用、开发和演示。Mynah 本身是面向生产的企业级架构（见[架构](/zh/guide/architecture)）：容器化部署、多 worker 并发配额、频道级发布管理、知识库与本能层都是同一套代码。正式上线请按[部署](/zh/guide/deploy)篇做多实例部署，镜像里的配置和数据可以直接迁过去。
:::

::: tip 镜像入口
- **AutoDL**：[CodeWithGPU · honwee/mynah/Mynah](https://www.codewithgpu.com/i/honwee/mynah/Mynah)，创建实例时在「社区镜像」里搜 `Mynah`，或从该页直接「AutoDL 创建实例」。已在 RTX 4090 实机跑通首启引导和语音对话。
- **UCloud 优云智算**：社区镜像正在制作，上线后补链接；在此之前可在任意 CUDA 12 / Ubuntu 22.04 基础镜像上按下面的步骤自己做。
:::

## 镜像里有什么

| 组件 | 说明 |
|---|---|
| FlashHead（Lite 权重） | 默认形象引擎，半身画布，约 6.5 GB 显存 |
| Luna / Nova 内置半身预设 | 含烘焙好的待机呼吸和害羞、笑、摇头、眨眼动作片段 |
| SenseVoice + Smart Turn | 语音识别 + 语义轮次（判断你是否说完） |
| EdgeTTS | 默认音色；想要克隆音色切 Qwen3-TTS |
| qwen2.5:7b（ollama） | 对话模型。AutoDL 镜像在首次启动时拉到数据盘；UCloud 镜像已内置 |
| PostgreSQL 16 + pgvector | 控制台、知识库、频道发布所需 |
| `cored` + 控制台 | 实时核心与管理后台，全部原生运行，无 Docker |

## 用法

```bash
~/mynah/mynahctl start        # 启动全部服务，末尾打印控制台初始密码
```

这些实例浏览器直接够不到（AutoDL 没有公网 UDP），所以在**自己电脑**上开一条隧道，把访客页、控制台和 WebRTC 的 TCP 端口一起转发：

```bash
ssh -N -L 8443:127.0.0.1:8443 -L 9443:127.0.0.1:9443 -L 8444:127.0.0.1:8444 -p <端口> root@<实例地址>
```

浏览器打开 `https://127.0.0.1:8443/`（自签证书，点"继续访问"），允许麦克风，开始对话；控制台 `https://127.0.0.1:9443/`。

::: tip 为什么三个端口
WebRTC 默认走 UDP，SSH 隧道只能转发 TCP。镜像里的 cored 以 `--ice-tcp :8444 --ice-nat-ip 127.0.0.1` 启动，向浏览器提供一个 127.0.0.1:8444 的被动 TCP 候选，媒体就从隧道走。UCloud 实例有公网 IP 时，把 `~/mynah/env` 里的 `ICE_NAT_IP` 改成公网 IP、开放三个 TCP 端口，就能不走隧道直连。
:::

常用命令：`mynahctl status | logs <服务> | restart | password`；端口、GPU、模型都在 `~/mynah/env`。

## 显卡

24 GB 跑默认配置（FlashHead ≈ 6.5 GB + 7B 模型 ≈ 5.5 GB + 语音识别 ≈ 1.4 GB）。16 GB 可用。12 GB 请把 `LLM_MODE=none`，在控制台「配置中心」填一个 OpenAI 兼容的云端模型地址。

## 自己做一个（镜像替你做的事）

运行 `bootstrap.sh` 前，可为 `cored`、Luna/Nova 预设包、Miniconda 和 Ollama 分别[指定 SHA-256 校验值](https://github.com/honwee/mynah/blob/main/deploy/cloud/README.md#optional-sha-256-verification)。请从独立于下载镜像站的可信来源获取校验值，并设置对应的环境变量，如 `MYNAH_CORED_SHA256`。变量未设置或值为空时，脚本会跳过对应文件的校验。

在一台 CUDA 12 / Ubuntu 22.04 的新实例上执行以下命令。

```bash
git clone https://github.com/honwee/mynah.git ~/mynah/src      # 国内可用 https://gitcode.com/honwee/mynah
bash ~/mynah/src/deploy/cloud/bootstrap.sh                    # UCloud 等大盘实例加 --llm bundled
~/mynah/mynahctl start
```

`bootstrap.sh` 会安装系统包，下载 `cored` 发布二进制与 Luna/Nova 预设包，并为全部 worker 创建一个共享的 conda 环境。脚本通过 conda-forge 安装 PostgreSQL 和 pgvector 并初始化数据库，克隆 FlashHead 并只下载 Lite 权重（约 8.4 GB，走 hf-mirror）。脚本还会从 ModelScope 下载 SenseVoice，安装 Ollama，生成自签证书和 `~/mynah/env`。下载默认使用国内镜像，可重新运行脚本继续安装。

::: warning 保存镜像前
请仅在专门用于制作镜像的临时实例上操作。`prepare-image` 会删除 PostgreSQL 集群和 TLS 密钥。默认情况下，所有克隆实例都继承同一个数据库密码。

请按[制作镜像前的检查步骤](https://github.com/honwee/mynah/blob/main/deploy/cloud/README.md#preparing-an-image-for-capture)执行 `mynahctl prepare-image --defer-db-init`，让每个克隆实例在首次启动时生成独立的数据库密码。旧版 `mynahctl` 可能会忽略该参数且不报错。所有检查通过后再保存镜像，期间不要重启服务。
:::

## 把实例当成笔记本的 GPU

也可以只用实例跑形象 worker，`cored` 和控制台放自己机器上。用隧道转发 9421（FlashHead worker 的 gRPC 端口），在本地设置 `AVATAR_ADDR=127.0.0.1:9421`。见[快速开始 · 远程形象 worker](./quickstart#路线-c-无显卡)。
