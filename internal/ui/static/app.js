"use strict";

// The page is deliberately plain: no framework, no build step, no bundle.
// It renders one JSON document into five tables, which is not a problem that
// needs a runtime shipped with it.

const $ = (id) => document.getElementById(id);
const out = $("out");
const status = $("status");

// ---------------------------------------------------------------- helpers

function el(tag, attrs = {}, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") n.className = v;
    else if (k === "style") n.style.cssText = v;
    else n.setAttribute(k, v);
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined) continue;
    n.append(kid instanceof Node ? kid : String(kid));
  }
  return n;
}

// group mirrors the terminal renderer: a thin gap every three digits, applied
// only for display. The JSON keeps plain decimals so it stays parseable.
function group(s) {
  if (typeof s !== "string" || s === "") return s;
  const neg = s.startsWith("-");
  const body = neg ? s.slice(1) : s;
  const [whole, frac] = body.split(".");
  if (!/^\d+$/.test(whole)) return s;
  const spaced = whole.replace(/\B(?=(\d{3})+(?!\d))/g, " ");
  return (neg ? "-" : "") + spaced + (frac ? "." + frac : "");
}

function shortAddr(a) {
  if (!a || a.length <= 16) return a;
  return a.slice(0, 8) + "…" + a.slice(-6);
}

function shortHash(h) {
  if (!h) return "";
  const s = h.startsWith("0x") ? h.slice(2) : h;
  return s.length <= 14 ? s : s.slice(0, 7) + "…" + s.slice(-5);
}

function stamp(iso) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  const day = String(d.getUTCDate()).padStart(2, "0");
  const mon = ["Jan", "Feb", "Mar", "Apr", "May", "Jun",
               "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"][d.getUTCMonth()];
  const hh = String(d.getUTCHours()).padStart(2, "0");
  const mm = String(d.getUTCMinutes()).padStart(2, "0");
  return `${day} ${mon} ${hh}:${mm}`;
}

// Durations arrive as Go nanoseconds, which is an integer, not a string.
function humanDuration(ns) {
  if (!ns || ns <= 0) return "0m";
  const s = Math.floor(ns / 1e9);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
  const d = Math.floor(h / 24);
  return h % 24 ? `${d}d ${h % 24}h` : `${d}d`;
}

function pct(v) {
  return (v ?? 0).toFixed(1) + "%";
}

// The counterparty of an incoming transfer is a source, not a destination.
// A heading that is wrong is worse than one that is generic.
function partyHeading(flow) {
  return flow === "incoming" ? "top sources"
       : flow === "all" ? "top counterparties"
       : "top destinations";
}

function partyColumn(flow) {
  return flow === "incoming" ? "from" : flow === "all" ? "party" : "to";
}

function section(title) {
  const s = el("section", { class: "block" }, el("h2", {}, title), el("hr"));
  out.append(s);
  return s;
}

function table(headers, rows) {
  const thead = el("thead", {}, el("tr", {},
    headers.map((h) => el("th", { class: h.num ? "num" : "" }, h.label))));
  const tbody = el("tbody", {}, rows.map((cells) =>
    el("tr", {}, cells.map((c, i) =>
      el("td", { class: [headers[i].num ? "num" : "", c.wide ? "wide" : ""].join(" ").trim() },
        c.node ?? c.text ?? c)))));
  return el("table", {}, thead, tbody);
}

// A narrow table on a narrow window scrolls sideways instead of forcing the
// whole page to.
function scroller(node) {
  return el("div", { class: "scroll" }, node);
}

function bar(sharePct) {
  const w = Math.max(0, Math.min(100, sharePct ?? 0));
  return el("span", { class: "bartrack" },
    el("span", { class: "barfill", style: `width:${w}%` }));
}

// ---------------------------------------------------------------- render

function render(data) {
  out.replaceChildren();

  const rep = data.report;
  renderSummary(rep, data);
  renderScreening(data.screening);

  if (!rep.transfers) {
    out.append(el("p", { class: "empty muted" },
      `No ${rep.flow || "outgoing"} transfers found.`
      + (rep.flow === "outgoing"
          ? " A wallet that only receives shows up empty here: switch Direction to in."
          : "")));
    renderHints(data);
    renderWarnings(data);
    return;
  }

  renderTokens(rep);
  renderDestinations(rep);
  renderSignals(rep);
  renderRecent(rep, data.transfers);
  renderWarnings(data);
}

function renderSummary(rep, data) {
  const dl = el("dl", { class: "summary" });
  const row = (k, v) => dl.append(el("dt", {}, k), el("dd", {}, v));

  row("address", rep.address);
  row("direction", rep.flow || "outgoing");
  if (rep.transfers) {
    row("window", `${stamp(rep.window.first)} → ${stamp(rep.window.last)}`
      + `  (${humanDuration(rep.window.span)})`);
  }
  row("transfers", String(rep.transfers));
  if (data.skipped?.length) {
    row("skipped", data.skipped.map((s) => `${s.provider} (${s.reason})`).join("; "));
  }

  const s = section("summary");
  s.append(dl);
}

// Placed right under the summary: a match is the one thing here that
// changes what the reader does next, so it goes where they already look.
function renderScreening(sc) {
  if (!sc) return;

  if (sc.error) {
    out.append(el("p", { class: "muted small", style: "margin:14px 2px" },
      "Sanctions screening unavailable: " + sc.error));
    return;
  }
  if (!sc.available) return;

  if (!sc.hits?.length && !sc.subject?.length) {
    let note = `Screened ${sc.checked} addresses against ${sc.entries} OFAC entries, no matches.`;
    if (sc.stale) note += " The list could not be refreshed and may be out of date.";
    out.append(el("p", { class: "muted small", style: "margin:14px 2px" }, note));
    return;
  }

  const s = el("section", { class: "block alert" }, el("h2", {}, "sanctions match"));

  for (const h of sc.subject || []) {
    s.append(
      el("p", {}, el("strong", {}, "This address is itself on the OFAC list.")),
      el("div", { class: "hit" },
        el("span", { class: "who" }, h.name),
        el("span", { class: "tag" }, h.network),
        ...(h.programs || []).map((p) => el("span", { class: "tag" }, p))));
  }

  if (sc.hits?.length) {
    s.append(el("p", {}, el("strong", {},
      `${sc.hits.length} of ${sc.checked} counterparties appear on the OFAC list.`)));
  }

  if (sc.stale) {
    s.append(el("p", { class: "muted small" },
      "The list could not be refreshed and may be out of date."));
  }

  for (const h of sc.hits) {
    s.append(el("div", { class: "hit" },
      el("span", { class: "who" }, h.name),
      el("span", { class: "addr muted" }, h.address),
      el("span", { class: "tag" }, `${h.network} · ${h.chain}`),
      el("span", { class: "tag" },
        `${h.transfers} transfer${h.transfers === 1 ? "" : "s"}`),
      h.total ? el("span", { class: "tag" }, h.total) : null,
      ...(h.programs || []).map((p) => el("span", { class: "tag" }, p))));
  }

  // Said plainly, because a bold heading invites the opposite assumption.
  s.append(el("p", { class: "muted small" },
    "A match means the address itself is designated. This checks direct "
    + "matches only, not exposure through intermediaries."));

  out.append(s);
}

function renderTokens(rep) {
  const s = section("tokens");
  s.append(scroller(table(
    [{ label: "token" }, { label: "chain" }, { label: "count", num: true },
     { label: "total", num: true }, { label: "largest", num: true },
     { label: "median", num: true }],
    rep.tokens.map((t) => [
      t.token.symbol || t.token.contract.slice(0, 10),
      t.chain,
      String(t.count),
      group(t.total),
      group(t.largest),
      group(t.median),
    ]))));
}

function renderDestinations(rep) {
  if (!rep.top_counterparties?.length) return;

  const label = rep.dominant_token?.symbol || "token";
  const s = section(`${partyHeading(rep.flow)} · ${label}`);
  s.append(scroller(table(
    [{ label: "#", num: true }, { label: "address" }, { label: "count", num: true },
     { label: "total", num: true }, { label: "share", num: true }, { label: "" }],
    rep.top_counterparties.map((c, i) => [
      String(i + 1),
      { node: el("span", { title: c.address }, shortAddr(c.address)) },
      String(c.count),
      group(c.total),
      pct(c.share_pct),
      { node: bar(c.share_pct) },
    ]))));
}

function renderSignals(rep) {
  const s = section("signals");
  const g = el("div", { class: "signals" });
  const row = (k, n, note) => g.append(
    el("div", { class: "k" }, k),
    el("div", { class: "n" }, n),
    el("div", { class: "muted" }, note || ""));

  row("concentration",
    `top 1 ${pct(rep.top1_share_pct)}   top 5 ${pct(rep.top5_share_pct)}`,
    `across ${rep.unique_counterparties} destinations`);

  row("round amounts",
    `${rep.round_amounts} of ${rep.transfers} (${Math.round(rep.round_amount_pct)}%)`,
    "whole token units, no fraction");

  row("busiest stretch",
    `${rep.burst.count} in ${humanDuration(rep.burst.window)}`,
    "from " + stamp(rep.burst.started_at));

  if (rep.window.longest_gap > 0) {
    row("longest quiet",
      humanDuration(rep.window.longest_gap),
      "after " + stamp(rep.window.gap_started));
  }

  s.append(g);
}

function renderRecent(rep, transfers) {
  if (!transfers?.length) return;

  const s = section(`recent · ${transfers.length}`);
  s.append(scroller(table(
    [{ label: "when" }, { label: "chain" }, { label: "amount", num: true },
     { label: "token" }, { label: partyColumn(rep.flow) }, { label: "tx" }],
    transfers.slice(0, 50).map((t) => [
      stamp(t.timestamp),
      t.chain,
      group(t.amount),
      t.token.symbol || "—",
      { node: el("span", { title: t.counterparty }, shortAddr(t.counterparty)) },
      { node: el("span", { title: t.tx_hash }, shortHash(t.tx_hash)) },
    ]))));

  if (transfers.length > 50) {
    s.append(el("p", { class: "muted small" }, `… and ${transfers.length - 50} more`));
  }
}

function renderHints(data) {
  const hints = [];
  if ($("token").value.trim()) {
    hints.push("Only the most recent page per chain is fetched, so a token "
      + "filter can match nothing while the wallet is active. Try it without "
      + "a token first.");
  }
  if (Number($("days").value) > 0) {
    hints.push("The day window may also be narrower than the activity.");
  }
  for (const h of hints) out.append(el("p", { class: "muted" }, h));
}

// Last and loudest when it is not empty: a total built from two sources out
// of three is a different number than one built from three.
function renderWarnings(data) {
  if (!data.failures?.length) return;

  const box = el("div", { class: "notice" },
    el("h2", {}, "INCOMPLETE"),
    el("p", {}, "These sources did not answer, so the totals above are partial."));

  for (const f of data.failures) {
    box.append(el("p", { class: "muted small" }, `${f.provider}: ${f.error}`));
  }
  out.append(box);
}

// ---------------------------------------------------------------- driving

let inFlight = null;

async function submit(ev) {
  ev?.preventDefault();

  const address = $("address").value.trim();
  if (!address) return;

  inFlight?.abort();
  inFlight = new AbortController();

  $("go").disabled = true;
  status.textContent = "looking…";
  status.className = "working";

  const q = new URLSearchParams({
    address,
    direction: $("direction").value,
    screen: $("screen").value,
    chains: $("chains").value.trim(),
    token: $("token").value.trim(),
    days: $("days").value.trim(),
    limit: $("limit").value.trim(),
  });

  const started = performance.now();
  try {
    const r = await fetch("api/report?" + q, { signal: inFlight.signal });
    const body = await r.json();

    if (!r.ok) throw new Error(body.error || `request failed (${r.status})`);

    render(body);
    const ms = Math.round(performance.now() - started);
    status.textContent = body.failures?.length ? `partial · ${ms} ms` : `${ms} ms`;
    history.replaceState(null, "", "?" + q);
  } catch (err) {
    if (err.name === "AbortError") return;

    // A TypeError from fetch means the connection itself failed, which here
    // only ever means the process is gone.
    const gone = err instanceof TypeError;
    out.replaceChildren(el("div", { class: "notice" },
      el("h2", {}, gone ? "NOT RUNNING" : "ERROR"),
      el("p", {}, gone
        ? "chainwatch is no longer running. Close this window and start chainwatch-app again."
        : err.message)));
    status.textContent = "failed";
    if (gone) markDead();
  } finally {
    if (!document.getElementById("dead")) $("go").disabled = false;
    status.className = "";
  }
}

// The heartbeat runs both ways. The server exits when the pings stop, which
// is what closing the window does; and the page notices when the pings stop
// being answered, which is what the server exiting looks like from here.
//
// Without the second half, a dead server shows up as "Failed to fetch" on
// the next search, which tells the reader nothing about what to do.
let missedBeats = 0;

function heartbeat() {
  setInterval(async () => {
    try {
      const r = await fetch("api/ping", { method: "POST", keepalive: true });
      if (!r.ok) throw new Error("ping rejected");
      missedBeats = 0;
      clearDead();
    } catch {
      if (++missedBeats === 3) markDead();
    }
  }, 2000);
}

function markDead() {
  if (document.getElementById("dead")) return;

  $("go").disabled = true;
  status.textContent = "stopped";
  document.body.prepend(el("div", { class: "notice", id: "dead" },
    el("h2", {}, "NOT RUNNING"),
    el("p", {}, "chainwatch is no longer running, so nothing can be looked up."),
    el("p", { class: "muted small" },
      "Close this window and start chainwatch-app again.")));
}

function clearDead() {
  const d = document.getElementById("dead");
  if (d) {
    d.remove();
    $("go").disabled = false;
    status.textContent = "";
  }
}

async function boot() {
  $("form").addEventListener("submit", submit);
  heartbeat();

  try {
    const meta = await (await fetch("api/meta")).json();
    $("version").textContent = meta.version;
    $("chainlist").replaceChildren(
      ...meta.chains.map((c) => el("option", { value: c })));
  } catch {
    /* the page still works without the hints */
  }

  // Deep links: the query string is restored so a window can be reopened on
  // the same question.
  const p = new URLSearchParams(location.search);
  if (p.get("address")) {
    for (const k of ["address", "direction", "screen", "chains", "token", "days", "limit"]) {
      if (p.get(k)) $(k).value = p.get(k);
    }
    submit();
  } else {
    $("address").focus();
  }
}

boot();
