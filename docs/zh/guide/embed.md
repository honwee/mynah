---
title: 嵌入访客组件 / SDK
---

# 嵌入访客组件 / SDK

标准访客页和 SDK 都会请求视频。[纯音频频道](./channels#audio-only)请使用 VRM 实验室或自定义 WebRTC 客户端。

## 第 0 层：一个链接

[发布频道](./channels)，把 URL 发出去。手机能用，不装 App。

## 第 1 层：iframe

以下示例假设访客端已在 `8443` 端口启用 [HTTPS](./deploy#tls)。请替换成实际的访客端地址。

```html
<iframe src="https://your-mynah:8443/channel/sales?k=TOKEN"
        allow="microphone; autoplay" style="width:100%;height:100vh;border:0"></iframe>
```

在发布管理里设置频道的域名白名单，限制哪些来源可以提交 offer。`allow` 属性允许 iframe 请求麦克风权限。

## 第 2 层：SDK

使用默认的 `--web web/user` 时，cored 提供浏览器 SDK `/sdk/mynah.js`（全局变量 `MynahSDK`）、压缩版 `/sdk/mynah.min.js` 和可运行的示例 `/sdk-example.html`。旧名 `/sdk/personalive.js` 仍可用。ES 模块源码在 `web/sdk/`。SDK 把数字人渲染进页面元素，把绿幕抠成透明画布，并暴露事件和**能力**，让数字人能在你的页面里做事。

```html
<div id="stage" style="width:480px;height:720px"></div>
<script src="https://your-mynah:8443/sdk/mynah.js"></script>
<script type="module">
  const human = new MynahSDK.Mynah({
    endpoint: "https://your-mynah:8443",
    slug: "sales",        // 已发布的频道
    token: "TOKEN",       // 令牌频道才需要
    mic: true,            // 请求麦克风
    chroma: true,         // 透明画布而不是绿幕
    bg: "",               // 或一张背景图 URL
  });
  human.mount(document.getElementById("stage"));
  human.on("subtitle", ({ text }) => console.log("数字人:", text));
  human.on("user",     ({ text }) => console.log("访客:", text));
  human.on("state",    (s) => console.log(s.state));   // idle | listening | thinking | speaking
  await human.connect();
  await human.say("您好，欢迎光临。");    // 原话播报
  // 也可以用 human.ask("今天有什么优惠？") 向配置好的对话大脑提问。
</script>
```

SDK 的 `token` 参数用于频道准入，值来自分享链接的 `?k=` 参数。如果 offer 应答包含 `session_token`，SDK 会在当前连接期间将它保存在内存中，调用 `say()`、`ask()` 和 `interrupt()` 时自动发送。

### 接口

| 方法 | 作用 |
|---|---|
| `mount(el)` | 渲染进 `el`（开抠像时是透明 canvas） |
| `connect()` / `disconnect()` | 建立 / 断开 WebRTC 会话 |
| `say(text)` | 原话播报 |
| `ask(text)` | 交给配置的大脑回答；可能触发能力 |
| `interrupt()` | 立刻停止说话 |
| `mic(on)` | 静音 / 取消静音麦克风轨道，不重协商 |
| `on(event, cb)` / `off(event, cb)` | 事件：`connected`、`disconnected`、`state`、`subtitle`、`user`、`tool`、`error` |
| `ability(def)` / `removeAbility(name)` | 注册一个模型可以调用的函数 |

### 能力：让数字人操作你的页面

```js
human.ability({
  name: "goto_page",
  description: "访客想看某条产品线时，打开大屏上对应的页面。",
  parameters: { type: "object", properties: { page: { type: "string" } }, required: ["page"] },
  blocking: false,
  run: ({ page }) => router.push(page),
});
```

模型看到 description 自己决定什么时候调，cored 通过数据通道把调用转给你的页面，你的 `run` 执行；`blocking` 为 true 时返回值会回灌进回答（等待时数字人说一句垫场话）。数字讲解员翻页、查订单，不用改任何服务端代码。

### 自定义元素

同样的事，声明式写法：

```html
<script defer src="https://your-mynah:8443/sdk/mynah.js"></script>
<mynah-avatar endpoint="https://your-mynah:8443" slug="sales" token="TOKEN">
  <mynah-ability name="goto_page" description="打开大屏上的某个页面"
                       parameters='{"type":"object","properties":{"page":{"type":"string"}}}'></mynah-ability>
</mynah-avatar>
```

## 第 3 层：裸 HTTP

1. **建立会话。** 调用 `POST /offer`，在 JSON 请求体中发送 WebRTC offer 的 `"type":"offer"` 和 `sdp`。已发布的频道用 `POST /channel/offer`，另传 `slug`，令牌模式还要传 `token`。
2. **读取应答。** 两个接口成功时都在 JSON 顶层返回 `"type":"answer"`、`sdp` 和 `sessionid`。若 cored 启用了 [`--require-session-token`](./deploy#要求访客提供会话令牌)（默认关闭），两者还会返回 `session_token`。`GET /channel/{slug}/config` 返回的公开展示配置也是未经包装的 JSON。
3. **控制会话。** 向 `/human`、`/interrupt_talk`、`/is_speaking`、`/action` 和 `/set_audiotype`（占位接口）发送 POST 请求时，在 JSON 请求体中传入 `sessionid`。若应答中有 `session_token`，五个接口都要一并传入。启用校验后，凭证缺失、无效或已过期时返回 HTTP 401。

例如，轮询 `POST /is_speaking` 时，请求体可写成 `{"sessionid":"100001","session_token":"…"}`，填入应答中的实际值。数字人没有说话时返回 `{"code":0,"data":false}`，鉴权失败时返回 `{"code":-1,"msg":"invalid session token"}`。解析 JSON 前请先检查 HTTP 状态码，触发限流时可能收到纯文本的 HTTP 429 响应。

## Agent

Agent 工具及其会话权限要求见 [DeepSeek Harness 插件指南](./agents)。
