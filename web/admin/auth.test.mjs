import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import test from "node:test";
import { runInNewContext } from "node:vm";
import Babel from "./vendor/babel-standalone-7.29.0.min.js";
import React from "./vendor/react-18.3.1.development.js";

const source = file => readFileSync(new URL("./app/" + file, import.meta.url), "utf8");
const jsx = file => Babel.transform(source(file), { presets: ["react"] }).code;
const app = [source("i18n.js"), source("api.js"), jsx("pages-auth.jsx"), jsx("main.jsx")].join("\n");

function find(node, type) {
  if (node?.type === type) return node;
  for (const child of React.Children.toArray(node?.props?.children)) {
    const match = find(child, type);
    if (match) return match;
  }
}

// Render AppInner and its real password form, including the global 401 listener.
// Only the HTTP responses, browser APIs and React hooks are simulated.
function consolePage(forced, response, lang = "zh") {
  const token = randomUUID();
  const stored = new Map([["pl_token", token], ["pl_lang", lang]]);
  if (forced) stored.set("pl_must_change", "1");
  const state = [], notices = [];
  let index;
  const ctx = {
    location: { hash: "#/" }, addEventListener() {},
    document: Object.assign(new EventTarget(), { getElementById() {} }),
    CustomEvent: Event, AbortController, clearTimeout, setTimeout,
    localStorage: {
      getItem: key => stored.get(key) ?? null,
      setItem: (key, value) => stored.set(key, value),
      removeItem: key => stored.delete(key),
    },
    sessionStorage: { getItem: () => null },
    async fetch(path) {
      const body = path === "/api/v1/auth/password" ? response : { code: 0, data: {} };
      return { status: body.code || 200, json: async () => body };
    },
    Field: "label", PasswordInput: "input", Btn: "button", Icon: "i",
    BrandMark: "img", Modal: "dialog", DashboardPage: "main",
    useToast: () => ({
      ok: text => notices.push(["ok", text]),
      error: text => notices.push(["error", text]),
    }),
    ReactDOM: { createRoot: () => ({ render() {} }) },
    React: {
      ...React,
      useState(initial) {
        const slot = index++;
        if (!(slot in state)) state[slot] = typeof initial === "function" ? initial() : initial;
        return [state[slot], value => { state[slot] = value; }];
      },
      useEffect(effect) {
        const slot = index++;
        if (!(slot in state)) state[slot] = effect();
      },
    },
  };
  ctx.window = ctx;
  runInNewContext(app, ctx);
  function render() {
    index = 0;
    return ctx.AppInner({ tweaks: {} });
  }
  if (!forced) find(render(), ctx.AdminMenu).props.onChangePassword();
  function form() {
    const page = render();
    const first = find(page, ctx.ForceChangePage);
    const element = find(first ? ctx.ForceChangePage(first.props) : page, ctx.PasswordForm);
    return ctx.PasswordForm(element.props);
  }
  async function submit() {
    const next = randomUUID();
    const fields = form().props.children;
    [randomUUID(), next, next].forEach((value, i) => find(fields[i], "input").props.onChange(value));
    await form().props.onSubmit({ preventDefault() {} });
  }
  function checkPage(signedIn) {
    const page = render();
    assert.ok(find(page, signedIn ? ctx.DashboardPage : ctx.LoginPage));
    assert.equal(find(page, ctx.Modal), undefined);
    assert.equal(stored.has("pl_must_change"), false);
    assert.ok(ctx.PL.token.get() === (signedIn ? token : null));
  }
  return { submit, checkPage, notices, form, stored };
}

for (const forced of [true, false]) {
  const flow = forced ? "first sign-in" : "account menu";

  test(flow + " keeps the current session by default", async () => {
    const page = consolePage(forced, { code: 0, data: { changed: true } });
    await page.submit();
    page.checkPage(true);
    assert.deepEqual(page.notices, [["ok", "密码已修改，当前登录保持有效"]]);
  });

  test(flow + " clears the session and requests a new sign-in after revocation", async () => {
    const response = { code: 0, data: { changed: true, reauth_required: true } };
    const page = consolePage(forced, response, forced ? "zh" : "en");
    await page.submit();
    page.checkPage(false);
    const message = forced ? "密码已修改，请使用新密码重新登录" : "Password changed. Sign in again with your new password.";
    assert.deepEqual(page.notices, [["ok", message]]);
  });

  test(flow + " returns to sign-in when the bearer is missing, expired or revoked", async () => {
    for (const msg of ["missing bearer token", "invalid or expired token"]) {
      const page = consolePage(forced, { code: 401, msg });
      await page.submit();
      page.checkPage(false);
      assert.deepEqual(page.notices, [["error", "登录已过期，请重新登录"]]);
    }
  });

  test(flow + " reports an incorrect current password on its field", async () => {
    const page = consolePage(forced, { code: 401, msg: "old password incorrect" });
    await page.submit();
    assert.equal(find(page.form(), "label").props.error, "当前密码不正确");
    assert.ok(page.stored.has("pl_token"));
    assert.equal(page.stored.has("pl_must_change"), forced);
    assert.deepEqual(page.notices, []);
  });
}

test("verification unavailable leaves the forced-change form open for retry", async () => {
  const page = consolePage(true, { code: 503, msg: "authentication temporarily unavailable" });
  await page.submit();
  assert.equal(find(page.form(), "label").props.error, undefined);
  assert.ok(page.stored.has("pl_token"));
  assert.ok(page.stored.has("pl_must_change"));
  assert.deepEqual(page.notices, []);
});
