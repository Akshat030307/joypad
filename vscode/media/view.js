/* global acquireVsCodeApi */
const host = acquireVsCodeApi();
const $ = (id) => document.getElementById(id);
const log = $('log'), input = $('input'), send = $('send');
let reply = null, text = '', busy = false, queued = 0;

function add(cls, content) {
  log.querySelector('.empty')?.remove();
  const el = document.createElement('section');
  el.className = cls;
  if (content) el.textContent = content;
  log.append(el);
  return el;
}

// draw shows text, with ``` blocks set apart. Everything goes in as plain text.
function draw(el, s) {
  el.replaceChildren();
  const parts = s.split(/^```([^\n]*)\n?/m); // text, language, code, language, text, ...
  for (let i = 0; i < parts.length; i += 2) {
    const inCode = (i / 2) % 2 === 1;
    const body = inCode ? parts[i].replace(/\n$/, '') : parts[i].trim();
    if (!body) continue;
    if (!inCode) { const p = document.createElement('p'); p.textContent = body; el.append(p); continue; }
    const box = document.createElement('div'), pre = document.createElement('pre'), bar = document.createElement('div');
    box.className = 'code'; bar.className = 'bar';
    pre.textContent = body;
    for (const [label, type] of [['Copy', 'copy'], ['Insert', 'insert']]) {
      const b = document.createElement('button');
      b.textContent = label;
      b.onclick = () => host.postMessage({ type, text: body });
      bar.append(b);
    }
    box.append(pre, bar);
    el.append(box);
  }
}

function paint() {
  queued = 0;
  if (!reply) return;
  const atEnd = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  draw(reply, text);
  if (atEnd) log.scrollTop = log.scrollHeight;
}

function setBusy(b) { busy = b; send.textContent = b ? 'Stop' : 'Send'; }

$('form').onsubmit = (e) => {
  e.preventDefault();
  if (busy) return host.postMessage({ type: 'stop' });
  const t = input.value.trim();
  if (!t) return;
  add('user', t);
  input.value = '';
  setBusy(true);
  host.postMessage({ type: 'send', text: t, include: $('include').checked });
};
input.onkeydown = (e) => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); if (!busy) $('form').requestSubmit(); }
};
$('model').onclick = () => host.postMessage({ type: 'model' });

addEventListener('message', ({ data: m }) => {
  switch (m.type) {
    case 'model': $('model').textContent = m.name; break;
    case 'selection': $('with').hidden = !m.text; $('what').textContent = m.text; break;
    case 'attach': $('include').checked = true; input.focus(); break;
    case 'clear': log.replaceChildren(); reply = null; setBusy(false); input.focus(); break;
    case 'start': reply = add('reply waiting', 'Waiting for the model'); text = ''; log.scrollTop = log.scrollHeight; break;
    case 'delta':
      if (!reply) break;
      if (m.thinking && !text) { reply.textContent = 'Thinking'; break; }
      reply.classList.remove('waiting');
      text += m.text ?? '';
      queued ||= requestAnimationFrame(paint);
      break;
    case 'end':
      paint();
      if (!text) reply?.remove();
      reply = null;
      setBusy(false);
      if (m.error) add('error', m.error);
      if (m.retry && !input.value) input.value = m.retry;
      break;
  }
});
$('with').hidden = true;
host.postMessage({ type: 'ready' });
