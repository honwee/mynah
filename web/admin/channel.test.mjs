import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { runInNewContext } from "node:vm";
import Babel from "./vendor/babel-standalone-7.29.0.min.js";
import React from "./vendor/react-18.3.1.development.js";

const source = file => readFileSync(new URL("./app/" + file, import.meta.url), "utf8");

function demo(tweaks = {}) {
  const window = { __plTweaks: tweaks };
  runInNewContext(source("mock.js"), { window, setTimeout: fn => fn() });
  return async (method, path, body, expected = 200) => {
    const result = await window.PLMock.handle(method, path, body, null, "mock.test");
    assert.equal(result.status, expected, result.body.msg);
    return result.body.data;
  };
}

test("mock only edits the frozen avatar when opted in, without changing tokens", async () => {
  const tweaks = {}, api = demo(tweaks);
  assert.equal((await api("GET", "/features")).features.channel_avatar_edit, undefined);
  const created = await api("POST", "/channels", { avatar: "f", voice: "old", access_mode: "token", brand_name: "Museum" });
  const read = () => api("GET", "/channels/1");
  const patch = (body, status) => api("PATCH", "/channels/1", body, status);
  await patch({ name: "First", avatar: "nova", audio_only: true, version: 9, access_token: "ignored" });
  const { channel: first } = await read();
  assert.deepEqual([first.name, first.avatar, first.audio_only, first.version], ["First", "f", false, 1]);

  tweaks.channelAvatarEdit = true;
  assert.equal((await api("GET", "/features")).features.channel_avatar_edit, true);
  await patch({ avatar: "missing", name: "Rejected", voice: "new", access_mode: "public" }, 400);
  assert.deepEqual((await read()).channel, first);
  await patch({ avatar: " nova ", voice: "new", access_mode: "token" });
  for (const body of [{}, { avatar: null }, { avatar: "nova", voice: "new" }]) await patch(body);
  const { channel, snapshot } = await read();
  assert.deepEqual([channel.version, channel.avatar, channel.voice], [2, "nova", "new"]);
  assert.deepEqual([snapshot.avatar, snapshot.voice], ["nova", "new"]);
  assert.equal(channel.access_token, created.access_token);
  assert.equal(channel.brand_name, "Museum");
  await patch({ avatar: "  " });
  await patch({ avatar: "" });
  const [cleared] = await api("GET", "/channels");
  assert.deepEqual([cleared.version, cleared.avatar, cleared.engine], [3, "", ""]);
  await api("PUT", "/config/avatar", { current: "luna" });
  assert.equal((await read()).channel.engine, "flashhead");
});

test("an audio-only channel ignores avatar edits and still accepts voice edits", async () => {
  const api = demo({ channelAvatarEdit: true });
  await api("POST", "/channels", { audio_only: true, avatar: "f" });
  await api("PATCH", "/channels/1", { avatar: "unknown", voice: "new" });
  const [ch] = await api("GET", "/channels");
  assert.deepEqual([ch.avatar, ch.engine, ch.voice, ch.version], ["", "", "new", 2]);
});

// Exercise the settings form with the same JSX and React versions as index.html.
const publish = Babel.transform(source("pages-publish.jsx"), { presets: ["react"] }).code;
function settings(features, audioOnly = false, rejectSave = false) {
  const ch = { id: 1, name: "First", avatar: "f", voice: "frozen", audio_only: audioOnly };
  const state = [], preloads = [], patches = [];
  let index;
  const context = {
    window: {}, t: s => s, Modal: "dialog", Field: "label", Btn: "button", useToast: () => ({ ok() {} }),
    PL: {
      async channelPatch(id, patch) {
        patches.push(patch);
        if (rejectSave) throw new Error("quota");
      },
      errText: e => e.message,
      avatarPreload: id => preloads.push(id),
    },
    React: {
      ...React, useEffect() {},
      useState(initial) {
        const slot = index++;
        if (!(slot in state)) state[slot] = initial;
        return [state[slot], value => { state[slot] = value; }];
      },
    },
  };
  runInNewContext(publish, context);
  function render() {
    index = 0;
    return context.ChannelSettingsModal({ ch, features, onSaved() {} }).props;
  }
  const fields = render().children.find(child => child.type === context.AvatarVoiceFields);
  const appearance = context.AvatarVoiceFields(fields.props).props.children.find(child => child?.props.label === "数字人形象");
  const save = () => render().footer.props.children.find(btn => btn.props.kind === "primary").props.onClick();
  return { select: appearance?.props.children, setVoice: fields.props.setVoice, save, patches, preloads };
}

test("settings require explicit feature support and a video channel", async () => {
  for (const [flag, audio] of [[undefined], [false], ["true"], [true, true]]) {
    const form = settings(flag == null ? null : { features: { channel_avatar_edit: flag } }, audio);
    assert.equal(form.select, undefined);
    await form.save();
    assert.equal("avatar" in form.patches[0], false);
    assert.deepEqual(form.preloads, []);
  }
});

test("settings send only changed bindings and only preload a new, nonempty selection", async () => {
  for (const id of ["f", "", "nova"]) {
    const form = settings({ features: { channel_avatar_edit: true } });
    assert.equal(form.select.props.value, "f");
    form.select.props.onChange({ target: { value: id } });
    await form.save();
    if (id === "f") assert.equal("avatar" in form.patches[0], false);
    else assert.equal(form.patches[0].avatar, id);
    assert.equal("voice" in form.patches[0], false);
    assert.deepEqual(form.preloads, id === "nova" ? ["nova"] : []);
  }
});

test("a rejected combined save does not preload the selected avatar", async () => {
  const form = settings({ features: { channel_avatar_edit: true } }, false, true);
  form.select.props.onChange({ target: { value: "nova" } });
  form.setVoice("reader");
  await form.save();
  assert.equal(form.patches[0].voice, "reader");
  assert.equal(form.patches[0].avatar, "nova");
  assert.deepEqual(form.preloads, []);
});
