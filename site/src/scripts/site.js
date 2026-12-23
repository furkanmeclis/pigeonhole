// Everything here improves a page that already works without it.
const root = document.documentElement;
const all = (sel, from = document) => [...from.querySelectorAll(sel)];

// ---------------------------------------------------------------- theme
const dark = matchMedia("(prefers-color-scheme: dark)");
const isDark = () => (root.dataset.theme ? root.dataset.theme === "dark" : dark.matches);
for (const button of all("[data-theme-toggle]")) {
  const show = () => button.setAttribute("aria-pressed", String(isDark()));
  button.hidden = false;
  show();
  dark.addEventListener("change", show);
  button.addEventListener("click", () => {
    const next = isDark() ? "light" : "dark";
    root.dataset.theme = next;
    show();
    try {
      localStorage.setItem("pigeonhole-theme", next);
    } catch {
      // Private windows may refuse storage; the choice then lasts until the page closes.
    }
  });
}

// ---------------------------------------------------------------- the rack
for (const rack of all("[data-rack]")) {
  const holes = all("[data-chat]", rack);
  const status = rack.querySelector('[role="status"]');
  // The opening plays once. Without the marker nothing can start it again.
  const settle = () => all("[data-first]", rack).forEach((n) => n.removeAttribute("data-first"));
  rack.addEventListener("animationend", (e) => e.animationName === "message-arrives" && settle());
  for (const hole of holes) {
    hole.addEventListener("click", () => {
      settle();
      const open = hole.getAttribute("aria-pressed") !== "true";
      hole.setAttribute("aria-pressed", String(open));
      rack.querySelector(`[data-row="${hole.dataset.chat}"]`).toggleAttribute("data-open", open);
      const n = holes.filter((h) => h.getAttribute("aria-pressed") === "true").length;
      const { some, none, all: every } = rack.dataset;
      status.textContent = n === 0 ? none : n === holes.length ? every : some.replace("{open}", n).replace("{shut}", holes.length - n);
    });
  }
}

// ---------------------------------------------------------------- videos
const pauseOthers = (video) => all("video").forEach((v) => v !== video && v.pause());
for (const film of all("[data-film]")) {
  const video = film.querySelector("video");
  const play = film.querySelector("[data-play]");
  const links = all("[data-t]", film);
  const start = () => video.play().catch(() => {});
  // Until the first play the poster stands alone with one button; then the player's controls take over.
  const poster = () => !video.controls && start();
  video.controls = false;
  play.hidden = false;
  play.addEventListener("click", () => {
    start();
    video.focus({ preventScroll: true });
  });
  video.addEventListener("click", poster);
  video.addEventListener("play", () => {
    play.hidden = true;
    pauseOthers(video);
    // On the next frame, or the click that started the video would also reach the new controls.
    requestAnimationFrame(() => (video.controls = true));
  });
  const mark = () => {
    const now = video.currentTime + 0.05;
    const at = links.filter((l) => Number(l.dataset.t) <= now).at(-1);
    for (const l of links) l === at ? l.setAttribute("aria-current", "step") : l.removeAttribute("aria-current");
  };
  video.addEventListener("timeupdate", mark);
  video.addEventListener("seeking", mark);
  for (const link of links) {
    link.addEventListener("click", (e) => {
      e.preventDefault();
      const jump = () => {
        video.currentTime = Number(link.dataset.t);
        start();
      };
      if (video.readyState > 0) return jump();
      video.addEventListener("loadedmetadata", jump, { once: true });
      video.preload = "auto";
      video.load();
    });
  }
}

// ---------------------------------------------------------------- message tabs
for (const box of all("[data-tabs]")) {
  const list = box.querySelector(".tabs");
  const tabs = all("[data-tab]", box);
  const panels = tabs.map((tab) => document.getElementById(tab.getAttribute("href").slice(1)));
  const select = (i, focus) => {
    tabs.forEach((tab, k) => {
      const on = k === i;
      tab.setAttribute("aria-selected", String(on));
      tab.tabIndex = on ? 0 : -1;
      panels[k].dataset.panel = on ? "on" : "";
      if (!on) panels[k].querySelector("video").pause();
    });
    if (focus) {
      tabs[i].focus({ preventScroll: true });
      tabs[i].scrollIntoView({ block: "nearest", inline: "nearest" });
    }
  };
  list.setAttribute("role", "tablist");
  tabs.forEach((tab, i) => {
    tab.setAttribute("role", "tab");
    tab.setAttribute("aria-controls", panels[i].id);
    panels[i].setAttribute("role", "tabpanel");
    tab.addEventListener("click", (e) => {
      e.preventDefault();
      select(i, true);
    });
    tab.addEventListener("keydown", (e) => {
      const to = { ArrowRight: i + 1, ArrowDown: i + 1, ArrowLeft: i - 1, ArrowUp: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
      if (to === undefined && e.key !== " ") return;
      e.preventDefault();
      select(to === undefined ? i : (to + tabs.length) % tabs.length, true);
    });
  });
  // A link such as /tr/#satis opens that audience.
  const fromHash = () => panels.findIndex((p) => `#${p.id}` === location.hash);
  select(Math.max(0, fromHash()), false);
  addEventListener("hashchange", () => fromHash() >= 0 && select(fromHash(), false));
}

// ---------------------------------------------------------------- settings that change the answer
for (const box of all("[data-rules]")) {
  const results = JSON.parse(box.dataset.results);
  const switches = Object.fromEntries(all("[data-rule]", box).map((s) => [s.dataset.rule, s]));
  const on = (id) => switches[id].getAttribute("aria-checked") === "true";
  const iban = box.querySelector("[data-iban]");
  const verdict = box.querySelector("[data-verdict]");
  const show = () => {
    const mark = document.createElement("mark");
    mark.textContent = "[IBAN]";
    iban.replaceChildren(on("mask") ? mark : iban.dataset.iban);
    // The order in which Pigeonhole itself checks a send.
    const key = !on("write") ? "write" : on("stop") ? "stop" : on("quiet") ? "quiet" : "sent";
    verdict.dataset.verdict = key;
    const [code, text] = verdict.children;
    code.textContent = results[key].code;
    code.hidden = !results[key].code;
    text.textContent = results[key].text;
  };
  for (const s of Object.values(switches)) {
    s.addEventListener("click", () => {
      s.setAttribute("aria-checked", String(s.getAttribute("aria-checked") !== "true"));
      show();
    });
  }
  show();
}

// ---------------------------------------------------------------- copy buttons
for (const box of all("[data-copy]")) {
  const button = box.querySelector("button");
  if (!navigator.clipboard) continue;
  const label = button.textContent;
  let timer;
  button.hidden = false;
  button.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(box.querySelector("code, p").textContent);
    } catch {
      return;
    }
    button.textContent = button.dataset.done;
    clearTimeout(timer);
    timer = setTimeout(() => (button.textContent = label), 2000);
  });
}
