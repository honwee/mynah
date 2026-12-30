import { AudioInput } from "./audio.mjs";
import { rest } from "./visemes.mjs";

const byId = id => document.getElementById(id);
const meters = Object.keys(rest).map(key => {
  const row = document.createElement("div");
  row.className = "meter";
  row.innerHTML = `<span>${key}</span><div><i></i></div><output aria-live="off"></output>`;
  byId("meters").append(row);
  return { key, bar: row.querySelector("i"), value: row.querySelector("output") };
});
const scope = byId("wave").getContext("2d");
let timing;
// Keep the last demo report available in DevTools after Stop.
window.mynahTiming = () => timing?.report();

const audio = new AudioInput((status, error) => {
  const active = status !== "Idle";
  byId("state").textContent = status;
  byId("state").classList.toggle("active", active);
  byId("stop").disabled = !active;
  byId("connect").disabled = status === "Connecting…" || status === "Channel audio";
  byId("speak").disabled = byId("interrupt").disabled = status !== "Channel audio";
  byId("source").textContent = active ? "Input level" : "No input";
  byId("audio-error").textContent = error ?? "";
  if (active) {
    timing = audio.current.timing;
    byId("delay").textContent = "— ms";
  } else display();
});

function picker(button, field, select) {
  const input = byId(field);
  byId(button).onclick = () => input.click();
  input.onchange = () => {
    if (input.files.length) select(input.files[0]);
    input.value = "";
  };
}
byId("demo").onclick = () => audio.start("Demo signal");
byId("mic").onclick = () => audio.start("Microphone");
byId("stop").onclick = () => audio.stop();
picker("audio-file", "audio", file => audio.start("Audio file", file));
window.addEventListener("pagehide", () => audio.stop());

const params = new URLSearchParams(location.search);
const motion = byId("motion");
motion.checked = params.get("motion") !== "0";
const slug = params.get("slug");
if (slug && /^[a-z0-9][a-z0-9-]{1,62}$/.test(slug)) {
  document.querySelector(".local").textContent = "Channel · " + slug;
  byId("channel").hidden = false;
  byId("connect").onclick = () => audio.start("Channel audio", { slug, token: params.get("k") || "" });
  byId("interrupt").onclick = () => audio.current?.controls?.interrupt();
  byId("channel").onsubmit = event => {
    event.preventDefault();
    const text = byId("text").value.trim();
    if (text) audio.current?.controls?.speak(text);
  };
}

let stage;
async function load(file) {
  byId("model-error").textContent = "";
  byId("load").disabled = byId("reset").disabled = true;
  byId("notice").hidden = false;
  byId("notice").textContent = "Loading avatar…";
  try {
    const label = await stage.load(file);
    byId("name").textContent = file?.name ?? "Pip";
    byId("rig").textContent = label ?? "Procedural avatar";
    byId("reset").hidden = !file;
    if (audio.current?.timing) {
      timing.reset(audio.context.currentTime * 1000);
      byId("delay").textContent = "— ms";
    }
  } catch {
    byId("model-error").textContent = "Could not load model. Choose a self-contained VRM, GLB or glTF file.";
  } finally {
    byId("notice").hidden = true;
    byId("load").disabled = byId("reset").disabled = false;
  }
}
picker("load", "model", load);
byId("reset").onclick = () => load();

// Diagnostics and audio remain usable if the CDN or WebGL is unavailable.
import("./avatar.mjs").then(({ createStage }) => {
  stage = createStage(byId("scene"), params.get("quality") === "low");
  byId("notice").hidden = true;
  byId("load").disabled = false;
}).catch(() => {
  byId("notice").textContent = "3D preview unavailable. Check WebGL 2 and access to cdn.jsdelivr.net, then reload.";
});

function display() {
  for (const { key, bar, value } of meters) {
    const weight = audio.weights[key];
    bar.style.transform = `scaleX(${weight})`;
    value.value = weight.toFixed(2);
  }
  byId("level").textContent = (audio.rms ? Math.round(20 * Math.log10(audio.rms)) : "−∞") + " dBFS";
  const { width, height } = scope.canvas;
  scope.clearRect(0, 0, width, height);
  scope.strokeStyle = "#bcff82";
  scope.lineWidth = 3;
  scope.beginPath();
  for (let x = 0; x < width; x++) {
    const sample = audio.samples[Math.floor(x * audio.samples.length / width)];
    scope.lineTo(x, height * (0.5 - Math.max(-0.49, Math.min(0.49, sample * 1.5))));
  }
  scope.stroke();
}

let previous = performance.now();
let windowStart = previous;
let frames = 0;
display();
function frame(now) {
  const elapsed = Math.max(0, now - previous);
  previous = now;
  audio.update();
  try {
    const driven = stage?.render(audio.weights, now / 1000, elapsed / 1000, audio.rms, motion.checked);
    if (driven && audio.current?.timing?.submit(
      1000 * audio.context.currentTime, performance.now(), audio.weights.closed <= 0.75,
    )) {
      const { p95Ms, submitted } = timing.report();
      byId("delay").textContent = `${Math.round(p95Ms.toSubmit)} ms (n=${submitted})`;
    }
  } catch {
    if (byId("reset").hidden) {
      stage = null;
      byId("load").disabled = true;
      byId("fps").textContent = "—";
    } else load();
    byId("model-error").textContent = "Could not render this avatar.";
  }
  if (stage) frames++;
  if (now - windowStart >= 1000) {
    if (stage) byId("fps").textContent = Math.round(1000 * frames / (now - windowStart));
    frames = 0;
    windowStart = now;
  }
  if (audio.current) display();
  requestAnimationFrame(frame);
}
requestAnimationFrame(frame);
