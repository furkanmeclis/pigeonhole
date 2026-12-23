// One walkthrough video as a page. `await setTime(t)` draws the frame at t seconds and nothing
// else moves it, so a frame always looks the same no matter when or in which order it is drawn.
//
//   ?id=developers&lang=tr     which scenario and language
//
// The app window shows photographs of the real UI (capture.mjs). The phone, the agent panel and
// the rack of pigeonholes are drawn here.

import { SCENARIOS, STEPS } from "../scenarios.mjs";

const q = new URLSearchParams(location.search);
const id = q.get("id") ?? "developers";
const lang = q.get("lang") ?? "tr";
const sc = SCENARIOS[id];
const L = sc[lang];
const W = L.work;

const T = {
  tr: {
    by: { developers: "Yazılımcılar için adım adım", sales: "Satış ekipleri için adım adım", shops: "Küçük işletmeler için adım adım", support: "Destek ekipleri için adım adım", agencies: "Ajanslar ve serbest çalışanlar için adım adım" },
    end: "Birçok agent, tek korunan kapı.",
    endSub: "Mac'inizde çalışır. Açık kaynak.",
    only: (p) => `Yalnızca ${p}`,
    mask: "Maskeleme açık",
    voice: "Transkripsiyon açık",
    closed: (p) => `${p} kapalı`,
    ask: { "claude-code": ["/mcp", "pigeonhole: giriş yapılıyor, kod"], codex: ["codex mcp login pigeonhole", "Tarayıcı açıldı, kod"], cursor: ["MCP › pigeonhole › Connect", "Tarayıcı açıldı, kod"], "claude-desktop": ["", "Yeniden açıldı. pigeonhole izninizi bekliyor…"] },
    others: ["Aile", "Halı saha salı", "Site yönetimi", "3-B velileri", "Banka", "Diş hekimi", "Kuzenler", "Ev sahibi"],
  },
  en: {
    by: { developers: "Step by step, for developers", sales: "Step by step, for sales teams", shops: "Step by step, for small businesses", support: "Step by step, for support teams", agencies: "Step by step, for agencies and freelancers" },
    end: "Many agents, one guarded door.",
    endSub: "Runs on your Mac. Open source.",
    only: (p) => `Only ${p}`,
    mask: "Masking on",
    voice: "Transcription on",
    closed: (p) => `${p} is closed`,
    ask: { "claude-code": ["/mcp", "pigeonhole: signing in, code"], codex: ["codex mcp login pigeonhole", "Browser opened, code"], cursor: ["MCP › pigeonhole › Connect", "Browser opened, code"], "claude-desktop": ["", "Reopened. pigeonhole is waiting for your approval…"] },
    others: ["Family", "Tuesday football", "Building residents", "Class 3B parents", "Bank", "Dentist", "Cousins", "Landlord"],
  },
}[lang];

// ---------------------------------------------------------------- math
const cl = (x, a = 0, b = 1) => Math.min(b, Math.max(a, x));
const p = (t, a, d) => cl((t - a) / d);
const eo = (x) => 1 - (1 - x) ** 3;
const eio = (x) => (x < 0.5 ? 4 * x ** 3 : 1 - (-2 * x + 2) ** 3 / 2);
const back = (x) => 1 + 2.2 * (x - 1) ** 3 + 1.2 * (x - 1) ** 2;
const lerp = (a, b, k) => a + (b - a) * k;
const hex = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));
const mix = (a, b, k) => {
  const [x, y] = [hex(a), hex(b)];
  return `rgb(${x.map((v, i) => Math.round(lerp(v, y[i], k))).join(" ")})`;
};
/** In over `d` from `a`, out over `o` until `b`. */
const span = (t, a, b, d = 0.35, o = 0.3) => Math.min(eo(p(t, a, d)), 1 - eio(p(t, b - o, o)));

const C = { navy: "#151c38", cube: "#202b52", hole: "#0a1026", cream: "#f4eedf", cream2: "#e6dcc8", mist: "#aeb9dc", mint: "#3dd6a3", amber: "#ffc94a", coral: "#ff7a59" };
const A = sc.accent;
document.documentElement.lang = lang;
document.documentElement.style.setProperty("--accent", A);

// ---------------------------------------------------------------- dom
const stage = document.getElementById("stage");
const el = (html, parent = stage) => {
  const d = document.createElement("div");
  d.innerHTML = html.trim();
  const n = d.firstElementChild;
  parent.append(n);
  return n;
};
const esc = (s) => s.replace(/[&<>]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;" })[c]);
const css = (n, o) => Object.assign(n.style, o);
const show = (n, o, y = 0, s = 1) => {
  n.style.opacity = o;
  n.style.visibility = o <= 0.001 ? "hidden" : "visible";
  n.style.transform = y || s !== 1 ? `translateY(${y}px) scale(${s})` : "none";
};

// The bird from the app icon, sitting; its box is the icon's arch (450..574, 478..650).
const SITTING = `<path d="M470 640 C470 598 494 584 516 586 C540 588 556 604 556 628 L556 640 Z" fill="#F4EDE1"/><circle cx="500" cy="572" r="22" fill="#F4EDE1"/><path d="M480 568 L462 576 L480 582 Z" fill="#FFC94A"/><circle cx="496" cy="568" r="5" fill="#151C38"/>`;
const ROBOT = (fill, ink) => `<g><rect x="17" y="1.5" width="2" height="7" fill="${fill}"/><circle cx="18" cy="2.6" r="2.6" fill="${fill}"/><rect x="1" y="16" width="4" height="9" rx="1.6" fill="${fill}"/><rect x="31" y="16" width="4" height="9" rx="1.6" fill="${fill}"/><rect x="4" y="8" width="28" height="24" rx="6.5" fill="${fill}"/><circle cx="12.6" cy="19" r="3.1" fill="${ink}"/><circle cx="23.4" cy="19" r="3.1" fill="${ink}"/><rect x="13.5" y="25.4" width="9" height="2" rx="1" fill="${ink}"/></g>`;

let uid = 0;
/** A pigeonhole: closed is a navy cube with its shutter down, open is the cream cube of the icon. */
function cube(parent, w, h, { slats = 8 } = {}) {
  const n = ++uid;
  const S = `<svg viewBox="0 0 248 ${h * (248 / w)}" width="${w}" height="${h}" xmlns="http://www.w3.org/2000/svg">
    <defs><clipPath id="arch${n}"><path d="M52 214 V112 a72 72 0 0 1 144 0 V214 Z"/></clipPath></defs>
    <rect class="c" x="3" y="3" width="242" height="${h * (248 / w) - 6}" rx="44"/>
    <path d="M52 214 V112 a72 72 0 0 1 144 0 V214 Z" fill="${C.hole}"/>
    <g clip-path="url(#arch${n})">
      <g class="b" ><g transform="translate(-470.5 -540.7) scale(1.161)">${SITTING}</g></g>
      <g class="s">${Array.from({ length: slats }, (_, i) => `<rect x="50" y="${36 + i * (180 / slats)}" width="148" height="${180 / slats - 3}" fill="${i % 2 ? "#3a4879" : "#34416f"}"/>`).join("")}</g>
    </g>
    <rect class="r" x="42" y="207" width="164" height="14" rx="7"/>
  </svg>`;
  const svg = el(S, parent);
  const [cu, bi, sh, pe] = ["c", "b", "s", "r"].map((k) => svg.querySelector(`.${k}`));
  return (open, bird, tint = null, k = 0) => {
    const base = mix(C.cube, C.cream, open);
    cu.setAttribute("fill", tint ? mix2(base, tint, k) : base);
    pe.setAttribute("fill", mix("#3a4879", "#c9bca2", open));
    sh.setAttribute("transform", `translate(0 ${-184 * eio(open)})`);
    bi.setAttribute("transform", `translate(0 ${(1 - bird) * 130})`);
  };
}
const mix2 = (rgb, h, k) => {
  const a = rgb.match(/\d+/g).map(Number);
  const b = hex(h);
  return `rgb(${a.map((v, i) => Math.round(lerp(v, b[i], k))).join(" ")})`;
};

// brand
const brand = el(`<div class="abs brand"><img src="/public/icon-256.png" alt=""><span>Pigeonhole</span></div>`);

// hook, poster and end share the rack
const rack = el(`<div class="abs rack"></div>`);
const plate = sc.contact ? sc.contact.name : L.project;
const names = [...T.others];
if (L.others) names.splice(4, 2, ...L.others);
names.splice(3, 0, plate);
const cells = names.map((nm, i) => {
  const c = el(`<div class="cell"><div class="plate">${esc(nm)}</div></div>`, rack);
  css(c, { left: `${(i % 3) * 272}px`, top: `${Math.floor(i / 3) * 304}px` });
  const set = cube(c, 248, 280);
  c.append(c.querySelector(".plate"));
  return { c, set, plate: c.querySelector(".plate") };
});
const wire = el(`<svg class="abs" style="left:0;top:0" width="1920" height="1080" viewBox="0 0 1920 1080" fill="none"><path stroke-width="12" stroke-linecap="round"/></svg>`);
const wirePath = wire.querySelector("path");
const chip = el(`<div class="abs agentchip" style="left:88px;top:842px"><svg viewBox="0 0 36 34">${ROBOT(C.navy, A)}</svg><span>${esc(sc.clientName)}</span></div>`);
const first = W.script[0];
const noteText = first.voice ? `▶ ${first.voice}` : first.text.length > 64 ? `${first.text.slice(0, 62).replace(/\s+\S*$/, "")}…` : first.text;
const note = el(`<div class="abs note" style="left:968px;top:292px"><b>${esc(first.who)}</b><span></span></div>`);
if (first.voice) note.querySelector("span").outerHTML = `<span style="display:flex;gap:12px;align-items:center"><svg width="26" height="26" viewBox="0 0 26 26"><path d="M7 4 L22 13 L7 22 Z" fill="${C.navy}"/></svg><span style="display:flex;gap:4px;align-items:center">${bars(26, 26)}</span>${first.voice}</span>`;
else note.querySelector("span").textContent = noteText;
function bars(n, h) {
  return Array.from({ length: n }, (_, i) => `<i style="display:block;width:5px;border-radius:3px;background:${C.navy};height:${Math.round(h * (0.25 + 0.75 * Math.abs(Math.sin(i * 1.7) * Math.cos(i * 0.6))))}px"></i>`).join("");
}

const poster = el(`<div class="abs say" style="top:236px"><h1>${esc(L.poster)}</h1><p>${esc(T.by[id])}</p></div>`);
const hookA = el(`<div class="abs say" style="top:236px"><h1 style="font-size:76px">${esc(L.hook[0])}</h1></div>`);
const hookB = el(`<div class="abs say" style="top:236px"><h1 style="font-size:76px">${esc(L.hook[1])}</h1></div>`);
const end = el(`<div class="abs say" style="top:236px"><h1>${esc(T.end)}</h1><p>${esc(T.endSub)}<br><span style="color:var(--cream);font-weight:600">github.com/furkanmeclis/pigeonhole</span></p></div>`);

// step list
const list = el(`<div class="abs steps"></div>`);
const rows = STEPS[lang].map(([h, s], i) => {
  const r = el(
    `<div class="step"><svg viewBox="0 0 58 66"><rect class="c" x="1" y="1" width="56" height="64" rx="15"/><path class="h" d="M13 52 V29 a16 16 0 0 1 32 0 V52 Z"/><text x="29" y="45" text-anchor="middle" font-family="Figtree" font-weight="700" font-size="24">${i + 1}</text><path class="k" d="M21 39 l6 6 l11 -13" fill="none" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/></svg><div><h2>${esc(h)}</h2><p>${esc(i === 4 ? W.sub : s)}</p></div></div>`,
    list,
  );
  r.style.top = `${i * 150}px`;
  return { r, c: r.querySelector(".c"), h: r.querySelector(".h"), n: r.querySelector("text"), k: r.querySelector(".k"), h2: r.querySelector("h2"), sub: r.querySelector("p") };
});

// app window
const win = el(`<div class="abs win"><div class="cam"><img decoding="sync"><img decoding="sync"></div></div>`);
const cam = win.querySelector(".cam");
const [imgA, imgB] = win.querySelectorAll("img");
const ring = el(`<div class="ring"></div>`, win);
const cursor = el(`<svg class="cursor" viewBox="0 0 34 44"><path d="M3 2 L3 34 L11.4 26.6 L16.8 39.4 L23 36.8 L17.6 24.4 L28.6 23.8 Z" fill="#0b0f1f" stroke="#fff" stroke-width="2.6" stroke-linejoin="round"/></svg>`, win);

// the AI app asking for access, shown over the window at the start of step 4
const [askCmd, askText] = T.ask[sc.client];
const client = el(`<div class="abs client"><div class="bar"><svg viewBox="0 0 36 34">${ROBOT(A, C.navy)}</svg><span>${esc(sc.clientName)}</span></div><div class="in">${askCmd ? `<div class="cmd"><code></code></div>` : ""}<div class="ans">${esc(askText)}${askCmd ? `<span class="code">K7P-Q2M</span>` : ""}</div></div></div>`);

// phone, gate, agent
const phone = el(`<div class="abs phone"><div class="screen"><div class="feed"></div><div class="head"><span class="ava">${esc(W.chat[0])}</span><span>${esc(W.chat)}</span></div></div></div>`);
const feed = phone.querySelector(".feed");
css(feed, { position: "absolute", inset: "0" });
const capA = el(`<div class="abs cap" style="left:656px;top:86px">WhatsApp</div>`);
const capB = el(`<div class="abs cap" style="left:1272px;top:86px">Agent</div>`);
const panel = el(`<div class="abs panel"><div class="bar"><svg viewBox="0 0 36 34">${ROBOT(A, C.navy)}</svg><span>${esc(sc.clientName)}</span></div><div class="body"></div></div>`);
const body = panel.querySelector(".body");
const gate = el(`<div class="abs" style="left:1094px;top:410px;width:148px;height:167px"></div>`);
const setGate = cube(gate, 148, 146);
const gateCap = el(`<div class="abs gatecap" style="top:574px"></div>`);
const bird = el(`<svg class="abs" width="104" height="86" viewBox="0 0 104 86" style="left:0;top:0">
  <g class="m"><rect x="42" y="57" width="32" height="21" rx="4" fill="${A}"/><path d="M43 60 L58 70 L73 60" stroke="${C.navy}" stroke-width="2.6" fill="none"/>
  <path d="M4 40 C18 34 30 30 48 30 C66 30 78 34 88 26 C94 44 78 62 54 62 C32 62 16 54 4 40 Z" fill="#F4EDE1"/>
  <circle cx="84" cy="25" r="13" fill="#F4EDE1"/><path d="M95 20 L104 26 L95 30 Z" fill="#FFC94A"/><circle cx="87" cy="22" r="2.8" fill="#151C38"/>
  <path class="w" d="M36 40 C28 20 34 6 46 0 C56 10 66 24 64 42 Z" fill="#DCD2BE"/></g></svg>`);
const wing = bird.querySelector(".w");
const birdM = bird.querySelector(".m");

// ---------------------------------------------------------------- timeline
const shots = `/video/.cache/shots/${id}/${lang}`;
const manifest = await (await fetch(`${shots}/manifest.json`)).json();
const HOOK = 4.3;
const END = 3.3;

// work: each script item gets a start time
let at = 1.3;
const work = W.script.map((s) => {
  const o = { ...s, at };
  if (s.phone === "in") at += s === first ? 2.0 : 1.35;
  else if (s.phone === "out") at += 1.9;
  else if (s.deny) at += 2.2;
  else if (s.tool === "send_message") at += 0.95;
  else at += s.tool ? 1.55 : 1.45;
  return o;
});
const WORK = at + 0.7;

const flat = Object.entries(manifest.steps).flatMap(([step, es], i) => es.map((e) => ({ ...e, step: i })));
const natural = flat.reduce((a, e) => a + e.d, 0);
const pace = cl((43.6 - HOOK - END - WORK) / natural, 0.95, 1.2);
const starts = [];
{
  let t = HOOK;
  let last = -1;
  for (const e of flat) {
    if (e.step !== last) {
      starts.push(t);
      last = e.step;
    }
    e.at = t;
    e.len = e.d * pace;
    t += e.len;
  }
  starts.push(t);
}
const T5 = starts[4];
const TE = T5 + WORK;
const DURATION = Math.round((TE + END) * 30) / 30;

// camera and cursor keyframes
const VW = manifest.view.width;
const VH = manifest.view.height;
const fit = (cx, cy, z) => {
  const hw = VW / z / 2;
  const hh = VH / z / 2;
  return { cx: cl(cx, hw, VW - hw), cy: cl(cy, hh, VH - hh), z };
};
let prevCam = fit(VW / 2, VH / 2, 1);
let prevCur = { x: 640, y: 560 };
for (const e of flat) {
  e.camFrom = prevCam;
  e.curFrom = prevCur;
  const f = e.focus;
  let to = prevCam;
  if (e.tag === "type") to = prevCam;
  else if (["start", "created", "approved", "client"].includes(e.tag)) to = fit(VW / 2, VH / 2, 1);
  else if (e.tag === "members") to = fit(620, 470, 1.36);
  else if (f) {
    // the whole dialog if that still magnifies it, otherwise its width and a pan along its height
    const whole = VH / (f.height + 44);
    const z = cl(whole >= 1.3 ? Math.min(VW / (f.width + 90), whole) : VW / (f.width + 90), 1, 1.75);
    const vis = VH / z;
    to = fit(f.x + f.width / 2, f.height + 30 <= vis ? f.y + f.height / 2 : e.cursor ? e.cursor.y : f.y + vis / 2 - 14, z);
  } else if (e.step === 3 && e.cursor && e.tag !== "card") to = fit(VW / 2, e.cursor.y, 1.55);
  else if (e.cursor) to = fit(e.cursor.x, e.cursor.y, 1.3);
  e.cam = to;
  prevCam = to;
  if (e.cursor) prevCur = e.cursor;
  if (e.tag === "approved") prevCur = { x: 690, y: 470 };
  if (e.tag === "client") prevCur = { x: 860, y: 420 };
  e.cur = prevCur;
}

// phone bubbles and agent lines, measured once
const bubbles = work.filter((s) => s.phone).map((s) => {
  const n = el(`<div class="bub ${s.phone}">${s.who && L.group.name === W.chat ? `<b>${esc(s.who)}</b>` : ""}<span></span></div>`, feed);
  const sp = n.querySelector("span");
  if (s.voice) sp.outerHTML = `<div class="voice"><span class="play"><svg width="20" height="22" viewBox="0 0 20 22"><path d="M3 2 L18 11 L3 20 Z" fill="#fff"/></svg></span><span class="bars">${bars(20, 42)}</span><span style="font-weight:600">${s.voice}</span></div>`;
  else sp.textContent = s.text;
  return { n, s };
});
const ARCH = `<svg viewBox="0 0 32 36"><rect width="32" height="36" rx="9" fill="${C.cream}"/><path d="M8 28 V16 a8 8 0 0 1 16 0 V28 Z" fill="${C.hole}"/></svg>`;
const TICK = `<svg viewBox="0 0 32 32"><circle cx="16" cy="16" r="15" fill="${A}"/><path d="M9.5 16.5 l4.6 4.6 l8.6 -9.6" stroke="${C.navy}" stroke-width="3.4" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
const lines = [{ s: { ask: true, at: 0.35 }, n: el(`<div class="line ask"><span></span></div>`, body) }];
for (const s of work.filter((x) => !x.phone)) {
  const out = s.deny ? `<span class="deny">${esc(s.deny)}</span>` : `${esc(s.out ?? s.detail ?? "")}${s.mask ? `<mark>${esc(s.mask)}</mark>` : ""}`;
  const n = el(`<div class="line"><div class="t">${s.tool ? ARCH : TICK}${s.tool ? `<code>${esc(s.tool)}</code>` : `<span>${esc(s.log)}</span>`}</div><div class="d">${s.arg ? `${esc(s.arg)}: ` : ""}${out}${s.tool && s.detail ? `<br>${esc(s.detail)}` : ""}</div></div>`, body);
  lines.push({ s, n });
}
lines[0].n.querySelector("span").textContent = W.prompt;

await document.fonts.load("700 40px Figtree");
await document.fonts.load("500 24px Figtree", "ğşİı");
await document.fonts.ready;
for (const b of bubbles) b.h = b.n.offsetHeight;
for (const l of lines) l.h = l.n.offsetHeight;
lines[0].n.style.height = `${lines[0].h}px`;

const cache = new Map();
const shot = async (img, file) => {
  if (img.dataset.f === file) return;
  img.dataset.f = file;
  img.src = `${shots}/${file}`;
  await img.decode();
};

// ---------------------------------------------------------------- frame
async function setTime(t) {
  t = cl(t, 0, DURATION);
  const tw = t - T5; // time inside step 5
  const te = t - TE; // time inside the end card
  const inHook = t < HOOK;
  const inUI = t >= HOOK - 0.35 && t < T5 + 0.3;
  const inWork = t >= T5 - 0.05 && t < TE + 0.35;
  const inEnd = te >= 0;

  // rack: open on the poster, shut during the hook, open again at the end
  const rackO = Math.max(1 - eio(p(t, HOOK - 0.45, 0.4)), eo(p(te, 0.1, 0.5)));
  show(rack, rackO, inEnd ? (1 - eo(p(te, 0.1, 0.6))) * 40 : -30 * eio(p(t, HOOK - 0.45, 0.4)));
  const open = inHook ? 1 - eio(p(t, 0.62, 0.34)) : eo(p(te, 0.95, 0.4));
  const sit = inHook ? 1 - eio(p(t, 0.45, 0.25)) : back(p(te, 1.2, 0.35));
  const knock = inHook ? Math.sin(p(t, 3.0, 0.4) * Math.PI * 4) * (1 - p(t, 3.0, 0.4)) * 7 : 0;
  cells.forEach(({ c, set, plate: pl }, i) => {
    const me = i === 3;
    set(me ? open : 0, me ? sit : 0, C.coral, me && inHook ? 0.75 * span(t, 3.0, 4.6, 0.12, 0.3) : 0);
    pl.style.color = me ? mix(C.cream, C.navy, open) : C.mist;
    c.style.transform = me ? `translateX(${knock}px)` : "none";
  });

  // agent chip and its wire
  const chipO = Math.max(1 - eio(p(t, HOOK - 0.45, 0.35)), eo(p(te, 0.15, 0.4)));
  show(chip, chipO);
  const x0 = 88 + chip.offsetWidth + 14;
  const y0 = 842 + chip.offsetHeight / 2;
  wirePath.setAttribute("d", `M${x0} ${y0} C ${x0 + 330} ${y0}, 700 546, 1030 546`);
  const len = wirePath.getTotalLength();
  let reach = inHook ? 1 - eio(p(t, 0.45, 0.4)) : eo(p(te, 0.45, 0.5));
  if (inHook && t > 2) reach = eio(p(t, 2.55, 0.45)) - 0.09 * eo(p(t, 3.0, 0.3));
  wirePath.setAttribute("stroke", inHook && t > 3.0 ? C.coral : A);
  wirePath.setAttribute("stroke-dasharray", `${Math.max(0.01, len * reach)} ${len * 2}`);
  wire.style.opacity = reach > 0.004 ? chipO : 0;

  // words
  show(poster, 1 - eio(p(t, 0.5, 0.28)), -18 * eio(p(t, 0.5, 0.28)));
  const up = eio(p(t, 2.3, 0.4));
  show(hookA, Math.min(eo(p(t, 0.86, 0.35)), 1 - eio(p(t, HOOK - 0.45, 0.3))) * lerp(1, 0.55, up), (1 - eo(p(t, 0.86, 0.4))) * 26);
  hookB.style.top = `${236 + hookA.offsetHeight + 34}px`;
  show(hookB, span(t, 2.35, HOOK - 0.1, 0.35, 0.3), (1 - eo(p(t, 2.35, 0.4))) * 26);
  const nIn = back(p(t, 1.15, 0.35));
  const nO = Math.min(p(t, 1.15, 0.12), 1 - eio(p(t, HOOK - 0.45, 0.3)));
  show(note, nO, 0, lerp(0.6, 1, nIn));
  show(end, eo(p(te, 0.2, 0.45)), (1 - eo(p(te, 0.2, 0.5))) * 26);

  // step list
  const listO = Math.min(eo(p(t, HOOK - 0.1, 0.4)), 1 - eio(p(te, -0.1, 0.35)));
  show(list, listO, 0);
  const cur = starts.findLastIndex((s) => t >= s - 0.001);
  rows.forEach((r, i) => {
    const on = eo(p(t, starts[i], 0.3));
    const done = eo(p(t, starts[i + 1] ?? TE - 0.55, 0.35));
    r.c.setAttribute("fill", done > 0 ? mix(A, C.cream, done) : mix(C.cube, A, on));
    r.h.setAttribute("fill", mix(C.hole, C.navy, on));
    r.n.setAttribute("fill", mix(C.mist, "#ffffff", on));
    r.n.setAttribute("opacity", 1 - done);
    r.k.setAttribute("stroke", C.cream);
    r.k.setAttribute("opacity", done);
    r.h2.style.color = i === cur ? C.cream : mix(C.mist, C.cream, on * 0.25);
    r.h2.style.opacity = lerp(0.62, 1, Math.max(on, 0) * (i === cur ? 1 : 0.35));
    const sO = Math.min(eo(p(t, starts[i] + 0.12, 0.3)), 1 - eio(p(t, (starts[i + 1] ?? 1e9) - 0.12, 0.2)));
    show(r.sub, sO, (1 - sO) * 8);
  });

  // app window
  const wO = inUI ? Math.min(eo(p(t, HOOK - 0.3, 0.4)), 1 - eio(p(t, T5 - 0.12, 0.3))) : 0;
  show(win, wO, (1 - eo(p(t, HOOK - 0.3, 0.55))) * 60 - 30 * eio(p(t, T5 - 0.12, 0.3)));
  if (wO > 0.001) {
    let k = flat.findLastIndex((e) => t >= e.at);
    if (k < 0) k = 0;
    const e = flat[k];
    const prev = flat[Math.max(0, k - 1)];
    const x = t - e.at;
    await Promise.all([shot(imgA, prev.file), shot(imgB, e.file)]);
    // a scroll is a cut: two offset copies of the same text would show through each other
    imgB.style.opacity = e.tag === "type" || e.tag === "scrolled" || k === 0 ? 1 : cl(x / 0.09 + 0.35);
    const m = eio(p(x, 0.05, Math.min(0.62, Math.max(0.05, e.len * 0.8))));
    const c = { cx: lerp(e.camFrom.cx, e.cam.cx, m), cy: lerp(e.camFrom.cy, e.cam.cy, m), z: lerp(e.camFrom.z, e.cam.z, m) };
    const S = (1200 / VW) * c.z;
    const ox = -(c.cx - VW / c.z / 2) * S;
    const oy = -(c.cy - VH / c.z / 2) * S;
    cam.style.transform = `translate(${ox}px, ${oy}px) scale(${S})`;
    const click = e.click ? e.at + e.len - 0.07 : Infinity;
    const go = eio(p(x, Math.max(0.02, e.len * 0.24), Math.max(0.12, e.len * 0.76 - 0.2)));
    const lift = Math.sin(go * Math.PI) * Math.min(26, Math.hypot(e.cur.x - e.curFrom.x, e.cur.y - e.curFrom.y) * 0.08);
    const cx = lerp(e.curFrom.x, e.cur.x, go);
    const cy = lerp(e.curFrom.y, e.cur.y, go) - lift;
    const press = Math.max(0, 1 - Math.abs(t - click) / 0.09);
    css(cursor, { left: `${ox + cx * S - 3}px`, top: `${oy + cy * S - 2}px`, transform: `scale(${1.12 - 0.16 * press})`, transformOrigin: "3px 2px", opacity: e.tag === "type" ? 0.0 : 1 });
    // the ring outlives its state by a few frames, so look at the previous click too
    const pc = prev.click ? prev.at + prev.len - 0.07 : -9;
    const rt = t >= click ? t - click : t - pc;
    const rp = t >= click ? e.cur : e.curFrom;
    const r = p(rt, 0, 0.42);
    css(ring, { left: `${ox + rp.x * S}px`, top: `${oy + rp.y * S}px`, opacity: rt >= 0 && r < 1 ? (1 - r) * 0.9 : 0, transform: `scale(${lerp(0.35, 1.7, eo(r))})`, borderColor: A });
  }

  // the AI app asks: slides up over the window, leaves when the owner clicks Review
  const ce = flat.find((e) => e.tag === "client");
  const card = flat.find((e) => e.tag === "card");
  const out = card.at + card.len - 0.25;
  const cO = span(t, ce.at + 0.1, out + 0.3, 0.3, 0.25);
  show(client, cO, (1 - eo(p(t, ce.at + 0.1, 0.4))) * 70 + eio(p(t, out, 0.3)) * 50);
  if (cO > 0) {
    if (askCmd) client.querySelector("code").textContent = askCmd.slice(0, Math.round(askCmd.length * p(t, ce.at + 0.4, 0.45))) || " ";
    client.querySelector(".ans").style.opacity = eo(p(t, ce.at + (askCmd ? 0.95 : 0.5), 0.25));
  }

  // phone, gate, agent
  const kO = inWork ? Math.min(eo(p(tw, 0.05, 0.4)), 1 - eio(p(te, -0.1, 0.35))) : 0;
  const kY = (1 - eo(p(tw, 0.05, 0.55))) * 60;
  for (const n of [phone, panel, gate, gateCap, capA, capB]) show(n, kO, kY);
  show(bird, 0);
  if (kO > 0.001) {
    // bubbles stack from the top and scroll once the screen is full
    let y = 126;
    const place = [];
    for (const b of bubbles) {
      const a = eo(p(tw, b.s.at, 0.3));
      place.push([b, y, a]);
      y += (b.h + 16) * a;
    }
    const over = Math.max(0, y - 800);
    for (const [b, by, a] of place) {
      b.n.style.top = `${by - over}px`;
      show(b.n, p(tw, b.s.at, 0.1), 0, lerp(0.7, 1, a ? back(p(tw, b.s.at, 0.32)) : 0));
      b.y = by - over + b.h / 2 + 150;
    }
    let ly = 28;
    const lp = [];
    for (const l of lines) {
      const a = eo(p(tw, l.s.at, 0.3));
      lp.push([l, ly, a]);
      ly += (l.h + 26) * a;
    }
    const lo = Math.max(0, ly - 748);
    for (const [l, yy, a] of lp) {
      l.n.style.top = `${yy - lo}px`;
      show(l.n, a, (1 - a) * 14);
      if (l.s.ask) {
        const c = Math.round(W.prompt.length * p(tw, 0.45, 0.75));
        l.n.querySelector("span").textContent = W.prompt.slice(0, c) || " ";
      }
    }
    // flights: phone to agent for every incoming message, agent to phone for every reply
    let state = { open: 1, bird: 0, tint: 0, cap: T.only(L.project) };
    if (sc.masking) state.cap = T.mask;
    if (first.voice) state.cap = T.voice;
    for (const s of work) {
      const inb = s.phone === "in";
      const outb = s.tool === "send_message";
      if (inb || outb) {
        const a = inb ? s.at + 0.55 : s.at + 0.05;
        const f = p(tw, a, inb ? 1.15 : 0.95);
        if (f <= 0 || f >= 1) continue;
        const gx = 1168;
        const gy = 494;
        const from = inb ? [1010, cl(bubbles.find((b) => b.s === s)?.y ?? 400, 240, 800)] : [1330, 560];
        const to = inb ? [1330, 470] : [1010, 620];
        // out, a moment inside the pigeonhole, on
        const h1 = p(f, 0, 0.4);
        const h2 = p(f, 0.6, 0.4);
        const rest = h1 >= 1 && h2 <= 0;
        const k = h2 > 0 ? eio(h2) : eio(h1);
        const [q0, q1] = h2 > 0 ? [[gx, gy], to] : [from, [gx, gy]];
        const bx = lerp(q0[0], q1[0], k);
        const by = lerp(q0[1], q1[1], k) - Math.sin(k * Math.PI) * 46;
        const fade = Math.min(1, h1 * 6, (1 - h2) * 6);
        if (rest) state.bird = 1;
        else {
          bird.style.opacity = fade;
          bird.style.visibility = "visible";
          bird.style.transform = `translate(${bx - 52}px, ${by - 43}px) scale(${inb ? 1.15 : -1.15}, 1.15)`;
          wing.setAttribute("transform", `rotate(${Math.sin(tw * 34) * 34} 48 38)`);
          birdM.setAttribute("transform", `rotate(${Math.cos(k * Math.PI) * -9} 52 43)`);
        }
      }
      if (s.deny) {
        const d = p(tw, s.at + 0.25, 0.3);
        if (d > 0) {
          state = { open: 1 - eio(d), bird: 0, tint: 0.8 * (1 - 0.35 * p(tw, s.at + 0.6, 0.6)), cap: T.closed(s.arg) };
        }
      }
    }
    setGate(state.open, state.bird, C.coral, state.tint);
    if (gateCap.textContent !== state.cap) gateCap.textContent = state.cap;
    gateCap.style.color = state.tint ? C.coral : C.cream;
  }
}

// sound cues for audio.mjs
const events = [];
events.push({ t: 0.66, k: "shut" }, { t: 1.15, k: "msg" }, { t: 3.0, k: "blocked" });
starts.forEach((s, i) => events.push({ t: s, k: "step", i }));
for (const e of flat) {
  if (e.tag === "type") events.push({ t: e.at, k: "key" });
  if (e.click) events.push({ t: e.at + e.len - 0.07, k: "click" });
  if (["added", "connected", "approved"].includes(e.tag)) events.push({ t: e.at + 0.05, k: e.tag === "approved" ? "approved" : "ok" });
  if (e.tag === "card") events.push({ t: e.at + 0.05, k: "ask" });
}
for (const s of work) {
  if (s.phone === "in") events.push({ t: T5 + s.at, k: "msg" }, { t: T5 + s.at + 0.6, k: "fly" });
  if (s.phone === "out") events.push({ t: T5 + s.at, k: "sent" });
  if (s.tool === "send_message") events.push({ t: T5 + s.at + 0.05, k: "fly" });
  if (s.deny) events.push({ t: T5 + s.at + 0.3, k: "blocked" });
  if (s.log) events.push({ t: T5 + s.at, k: "ok" });
}
events.push({ t: TE + 1.0, k: "open" });

window.DURATION = DURATION;
window.META = { id, lang, duration: DURATION, steps: starts.map((s) => +s.toFixed(2)), end: +TE.toFixed(2), pace: +pace.toFixed(3), events: events.sort((a, b) => a.t - b.t) };
window.setTime = setTime;
await setTime(Number(q.get("t") ?? 0));
window.READY = true;
