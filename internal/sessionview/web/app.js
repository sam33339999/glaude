// glaude view — draws what /api/sessions gives. Everything taken from a log
// goes into the page as text (textContent). The one exception is an
// assistant text block's markdown, which the server already rendered and
// sanitised; see renderBlock.
'use strict';

const RESULT_PREVIEW_LINES = 200;

const sidebar = document.getElementById('sessions');
const main = document.getElementById('main');

let sessions = [];
let current = null;          // the Session being shown
let agentRows = new Map();   // agentId → {row, process}: where its log hangs
let loadSeq = 0;             // drops the response of a session clicked away from

// ── small helpers ───────────────────────────────────────────────────────────

function el(tag, cls, text) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined && text !== null) n.textContent = text;
  return n;
}

function pad(n) { return String(n).padStart(2, '0'); }

function validDate(s) {
  const d = new Date(s);
  return isNaN(d) || d.getFullYear() < 2000 ? null : d;
}

function fmtDateTime(s) {
  const d = validDate(s);
  return d ? pad(d.getMonth() + 1) + '/' + pad(d.getDate()) + ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes()) : '';
}

function fmtClock(s) {
  const d = validDate(s);
  return d ? pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds()) : '';
}

function fmtDuration(ms) {
  if (!ms) return '';
  if (ms < 1000) return ms + 'ms';
  if (ms < 60000) return (ms / 1000).toFixed(1) + 's';
  const s = Math.round(ms / 1000);
  return Math.floor(s / 60) + '分' + (s % 60) + '秒';
}

function fmtBytes(n) {
  if (n < 1024) return n + ' B';
  if (n < 1024 * 1024) return Math.round(n / 1024) + ' KB';
  return (n / 1024 / 1024).toFixed(1) + ' MB';
}

// A collapsed section whose body is built the first time it is opened, so a
// long conversation does not create every node up front.
function lazy(cls, summaryNodes, build) {
  const d = el('details', cls);
  const s = el('summary');
  for (const n of [].concat(summaryNodes)) s.append(n);
  d.append(s);
  let built = false;
  d.addEventListener('toggle', () => {
    if (!d.open || built) return;
    built = true;
    const body = el('div', 'body');
    build(body);
    d.append(body);
  });
  return d;
}

async function api(path) {
  const res = await fetch(path);
  let data = null;
  try { data = await res.json(); } catch (e) { /* not JSON */ }
  if (!res.ok) throw new Error((data && data.error) || ('HTTP ' + res.status));
  return data;
}

// ── session list ────────────────────────────────────────────────────────────

function renderList() {
  sidebar.replaceChildren();
  if (sessions.length === 0) {
    sidebar.append(el('p', 'empty', '這個專案還沒有對話記錄'));
    return;
  }
  for (const s of sessions) {
    const a = el('a', 'session' + (s.unreadable ? ' unreadable' : ''));
    a.href = '#/s/' + encodeURIComponent(s.id);
    a.dataset.id = s.id;
    const meta = el('span', 'meta', fmtDateTime(s.modTime));
    if (s.hasAgents) {
      const mark = el('span', 'forked', '⑂');
      mark.title = '有派工記錄';
      meta.append(' ', mark);
    }
    if (!s.unreadable) meta.append(' · ' + s.messageCount + ' 則');
    a.append(meta, el('span', 'title', s.title));
    sidebar.append(a);
  }
  markSelected();
}

function markSelected() {
  const id = selectedID();
  for (const a of sidebar.querySelectorAll('a.session')) {
    a.classList.toggle('selected', a.dataset.id === id);
  }
}

function selectedID() {
  const m = /^#\/s\/(.+)$/.exec(location.hash);
  if (!m) return '';
  try { return decodeURIComponent(m[1]); } catch (e) { return ''; } // a mangled hash selects nothing
}

// ── conversation ────────────────────────────────────────────────────────────

async function showSelected() {
  markSelected();
  const id = selectedID();
  if (!id) {
    if (sessions.length > 0) location.hash = '#/s/' + encodeURIComponent(sessions[0].id);
    else main.replaceChildren(el('p', 'empty', '這個專案還沒有對話記錄'));
    return;
  }
  const seq = ++loadSeq;
  main.replaceChildren(el('p', 'empty', '載入中…'));
  let s;
  try {
    s = await api('/api/sessions/' + encodeURIComponent(id));
  } catch (err) {
    if (seq === loadSeq) main.replaceChildren(el('p', 'error', '無法載入這場對話：' + err.message));
    return;
  }
  if (seq !== loadSeq) return;
  current = s;
  agentRows = new Map();
  renderSession(s);
}

function renderSession(s) {
  main.replaceChildren();
  const head = el('header', 'session-head');
  head.append(el('h2', null, s.title), el('p', 'meta', s.id));
  main.append(head);

  let skipped = s.skipped;
  for (const id of Object.keys(s.agents)) skipped += s.agents[id].skipped;
  if (skipped > 0) main.append(el('p', 'warning', '略過 ' + skipped + ' 行無法解析的記錄'));

  const ctx = { agent: '' };
  for (const item of s.items) main.append(renderItem(item, ctx));
  if (s.items.length === 0) main.append(el('p', 'empty', '這場對話沒有訊息'));

  if (s.unlinked.length > 0) {
    const sec = el('section', 'unlinked');
    sec.append(el('h3', null, '其他派工與背景工作'));
    sec.append(el('p', 'meta', '沒有對應到主對話任何工具呼叫的記錄：背景記憶處理、以 / 指令派出的 agent。'));
    for (const id of s.unlinked) sec.append(renderUnlinked(s.agents[id]));
    main.append(sec);
  }
  main.scrollTop = 0;
  window.scrollTo(0, 0);
}

const ROLE_LABEL = { user: '你', assistant: '助理', system: '系統', notification: '通知' };

function renderItem(item, ctx) {
  if (item.kind === 'notification') return renderNotification(item);

  const row = el('article', 'item ' + item.kind);
  const gutter = el('div', 'gutter');
  gutter.append(el('span', 'role', ROLE_LABEL[item.kind] || item.kind), el('time', null, fmtClock(item.time)));
  const body = el('div', 'content');
  row.append(gutter, body);

  if (item.kind === 'system') {
    const text = item.blocks.map(b => b.text || '').join('\n');
    const first = text.trim().split('\n')[0];
    const label = first.length > 80 ? first.slice(0, 80) + '…' : first;
    body.append(lazy('fold', el('span', 'meta', label), into => into.append(el('pre', 'plain', text))));
    return row;
  }
  for (const b of item.blocks) body.append(renderBlock(b, item.kind, ctx));
  return row;
}

function renderBlock(b, kind, ctx) {
  switch (b.kind) {
    case 'text': {
      if (kind === 'assistant' && b.html) {
        const body = el('div', 'markdown');
        body.innerHTML = b.html; // server-rendered markdown: the only HTML taken from a log
        return body;
      }
      return el('div', 'plain', b.text);
    }
    case 'thinking':
      return lazy('fold thinking', el('span', 'meta', '思考'), into => into.append(el('pre', 'plain', b.text)));
    case 'tool':
      return renderTool(b.tool, ctx);
    case 'image':
      return renderImage(b.image, ctx);
  }
  return el('div', 'meta', '（未知的內容類型 ' + b.kind + '）');
}

function renderImage(ref, ctx) {
  const wrap = el('div', 'image');
  const btn = el('button', 'load-image', '圖片 ' + (ref.mediaType || '') + ' · ' + fmtBytes(ref.bytes) + '（點一下載入）');
  btn.type = 'button';
  btn.addEventListener('click', () => {
    const img = el('img');
    img.alt = '對話中的圖片';
    let src = '/api/sessions/' + encodeURIComponent(current.id) + '/image?line=' + ref.line + '&path=' + encodeURIComponent(ref.path);
    if (ctx.agent) src += '&agent=' + encodeURIComponent(ctx.agent);
    img.src = src;
    wrap.replaceChildren(img);
  });
  wrap.append(btn);
  return wrap;
}

function statusBadge(tc) {
  if (!tc.hasResult) return el('span', 'badge pending', '沒有結果');
  return tc.isError ? el('span', 'badge bad', '✗ 失敗') : el('span', 'badge ok', '✓');
}

function endBadge(log) {
  if (log.error) return el('span', 'badge bad', '✗ 記錄讀不了');
  const e = log.end;
  if (!e) return el('span', 'badge pending', '未結束');
  const dur = fmtDuration(e.durationMs);
  if (e.kind === 'error') return el('span', 'badge bad', '✗ error' + (dur ? ' · ' + dur : ''));
  const ok = !e.stopReason || e.stopReason === 'end_turn';
  return el('span', 'badge ' + (ok ? 'ok' : 'warn'), (ok ? '✓ ' : '') + (e.stopReason || 'done') + (dur ? ' · ' + dur : ''));
}

function renderTool(tc, ctx) {
  const log = tc.agentId && !ctx.agent ? current.agents[tc.agentId] : null;
  const spawn = log && tc.agentRole === 'spawn';

  const head = [el('span', 'tool-name', '⚙ ' + tc.name), el('span', 'tool-summary', tc.summary)];
  head.push(spawn ? endBadge(log) : statusBadge(tc));
  if (spawn) head.push(el('span', 'badge agent', (log.type || 'agent') + ' · ' + tc.agentId));

  const row = lazy('tool' + (tc.isError ? ' failed' : '') + (spawn ? ' spawn' : ''), head, into => {
    into.append(el('h4', null, '輸入'));
    into.append(el('pre', 'plain', JSON.stringify(tc.input, null, 2)));

    if (spawn) {
      const proc = lazy('fold process', el('span', null, '派工過程（' + log.entries.length + ' 筆，' + log.rounds + ' 輪）'),
        body => renderAgentLog(log, body));
      into.append(proc);
      agentRows.get(tc.agentId).process = proc;
      into.append(lazy('fold', el('span', null, '回給主對話的結果'), body => {
        renderResult(tc, body, ctx);
        renderNotifications(log, body);
      }));
      return;
    }
    if (log) into.append(jumpLink(tc.agentId, '跳到派工過程（' + tc.agentId + '）'));
    into.append(el('h4', null, '結果'));
    renderResult(tc, into, ctx);
  });
  if (spawn) agentRows.set(tc.agentId, { row: row, process: null });
  return row;
}

function renderResult(tc, into, ctx) {
  if (!tc.hasResult) {
    into.append(el('p', 'meta', '沒有結果（呼叫被中斷，或對話還在進行）'));
    return;
  }
  const blocks = tc.result || [];
  if (blocks.length === 0) into.append(el('p', 'meta', '（空的結果）'));
  for (const b of blocks) {
    if (b.kind === 'image') { into.append(renderImage(b.image, ctx)); continue; }
    into.append(longText(b.text || '', tc.isError));
  }
}

// The task notifications the main conversation received for an agent: how a
// background agent's result came back.
function renderNotifications(log, into) {
  for (const n of log.notifications) {
    into.append(el('h4', null, '完成通知 ' + fmtClock(n.time)));
    into.append(el('pre', 'plain', n.blocks.map(b => b.text || '').join('\n')));
  }
}

// Long output shows its first lines with a button for the rest.
function longText(text, failed) {
  const wrap = el('div');
  const lines = text.split('\n');
  const pre = el('pre', 'plain' + (failed ? ' failed' : ''));
  wrap.append(pre);
  if (lines.length <= RESULT_PREVIEW_LINES) {
    pre.textContent = text;
    return wrap;
  }
  pre.textContent = lines.slice(0, RESULT_PREVIEW_LINES).join('\n');
  const more = el('button', 'more', '顯示全部（' + lines.length + ' 行）');
  more.type = 'button';
  more.addEventListener('click', () => { pre.textContent = text; more.remove(); });
  wrap.append(more);
  return wrap;
}

function renderNotification(item) {
  const row = el('article', 'item notification');
  const gutter = el('div', 'gutter');
  gutter.append(el('span', 'role', ROLE_LABEL.notification), el('time', null, fmtClock(item.time)));
  const body = el('div', 'content');
  body.append(el('span', null, item.agentId + ' 完成通知 '), jumpLink(item.agentId, '→ 跳到派工'));
  row.append(gutter, body);
  return row;
}

function jumpLink(agentId, label) {
  const b = el('button', 'jump', label);
  b.type = 'button';
  b.addEventListener('click', () => jumpToAgent(agentId));
  return b;
}

function jumpToAgent(agentId) {
  const target = agentRows.get(agentId);
  if (!target) return;
  target.row.open = true;           // builds its body, which sets target.process
  // toggle fires asynchronously; open the process section once it exists.
  setTimeout(() => {
    if (target.process) target.process.open = true;
    target.row.scrollIntoView({ behavior: 'smooth', block: 'start' });
    target.row.classList.add('flash');
    setTimeout(() => target.row.classList.remove('flash'), 1600);
  }, 0);
}

// ── agent logs ──────────────────────────────────────────────────────────────

function renderAgentLog(log, into) {
  if (log.error) {
    into.append(el('p', 'error', '這份記錄讀不了：' + log.error));
    return;
  }
  if (log.entries.length === 0) into.append(el('p', 'meta', '（沒有內容）'));
  const ctx = { agent: log.id };
  let round = 0;
  for (const e of log.entries) {
    switch (e.kind) {
      case 'message':
        into.append(renderItem(e.item, ctx));
        break;
      case 'tool': {
        const row = el('div', 'ext-tool');
        row.append(el('span', 'tool-name', '⚙ ' + (e.title || e.toolCallId || '工具呼叫')), el('span', 'badge ' + extStatusClass(e.status), e.status || ''));
        into.append(row);
        break;
      }
      case 'plan':
      case 'notice': {
        const box = el('div', 'note ' + e.kind);
        box.append(el('span', 'label', e.kind === 'plan' ? '計畫' : '提示'), el('pre', 'plain', e.text || ''));
        into.append(box);
        break;
      }
      case 'result':
      case 'error': {
        round++;
        const parts = ['第 ' + round + ' 輪', e.kind === 'error' ? 'error' : (e.stopReason || 'done')];
        if (e.model) parts.push(e.model);
        if (e.durationMs) parts.push(fmtDuration(e.durationMs));
        const line = el('div', 'round-end' + (e.kind === 'error' ? ' failed' : ''), parts.join(' · '));
        into.append(line);
        if (e.kind === 'error' && e.error) into.append(el('pre', 'plain failed', e.error));
        break;
      }
    }
  }
}

function extStatusClass(status) {
  if (status === 'completed') return 'ok';
  if (status === 'failed') return 'bad';
  return 'pending';
}

function renderUnlinked(log) {
  const head = [el('span', 'tool-name', log.id)];
  if (log.type && log.type !== log.id) head.push(el('span', 'tool-summary', log.type));
  head.push(el('span', 'badge agent', log.rounds + ' 輪'), endBadge(log));
  const row = lazy('tool spawn', head, into => {
    renderAgentLog(log, into);
    renderNotifications(log, into);
  });
  agentRows.set(log.id, { row: row, process: null });
  return row;
}

// ── start ───────────────────────────────────────────────────────────────────

async function start() {
  try {
    const data = await api('/api/sessions');
    sessions = data.sessions;
    document.getElementById('cwd').textContent = data.cwd;
  } catch (err) {
    sidebar.replaceChildren(el('p', 'error', '無法讀取對話清單：' + err.message));
    main.replaceChildren();
    return;
  }
  renderList();
  showSelected();
}

window.addEventListener('hashchange', showSelected);
start();
