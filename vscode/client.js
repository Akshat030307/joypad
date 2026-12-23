// Talks to the local API of the joypad program.
const { execFile } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

function program(setting) {
  if (setting) return setting;
  const usual = path.join(os.homedir(), '.local', 'bin', 'joypad');
  return fs.existsSync(usual) ? usual : 'joypad';
}

// info returns the address and key, and whether anything is listening.
function info(bin) {
  return new Promise((resolve, reject) => {
    execFile(bin, ['api', '--json'], { timeout: 10000 }, (err, out) => {
      if (err) {
        return reject(new Error(err.code === 'ENOENT'
          ? 'The joypad program was not found. Run scripts/setup.sh, or set joypad.path.'
          : `joypad api failed: ${err.message}`));
      }
      try { resolve(JSON.parse(out)); } catch (e) { reject(e); }
    });
  });
}

async function request(api, route, options = {}) {
  const res = await fetch(api.url + route, { ...options, headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${api.key}` } });
  if (!res.ok) {
    const text = await res.text();
    let message = text;
    try { message = JSON.parse(text).error.message; } catch { /* not JSON */ }
    throw new Error(message || `the local API answered ${res.status}`);
  }
  return res;
}

async function models(api) {
  return (await (await request(api, '/models')).json()).data;
}

// chat streams a reply. on receives { text } and { thinking } pieces.
async function chat(api, body, signal, on) {
  const res = await request(api, '/chat/completions', { method: 'POST', body: JSON.stringify({ ...body, stream: true }), signal });
  const decoder = new TextDecoder();
  let rest = '', all = '', done = false;
  for await (const chunk of res.body) {
    const lines = (rest + decoder.decode(chunk, { stream: true })).split('\n');
    rest = lines.pop();
    for (const line of lines) {
      if (!line.startsWith('data: ')) continue;
      const data = line.slice(6).trim();
      if (data === '[DONE]') { done = true; continue; }
      const event = JSON.parse(data);
      if (event.error) throw new Error(event.error.message);
      const delta = event.choices?.[0]?.delta ?? {};
      if (delta.reasoning_content) on({ thinking: delta.reasoning_content });
      if (delta.content) { all += delta.content; on({ text: delta.content }); }
    }
  }
  if (!done) throw new Error('the reply was cut off');
  return all;
}

// code takes the code out of a reply, which models like to wrap in ``` marks.
function code(reply) {
  const fenced = reply.match(/^\s*(`{3,})[^\n]*\n([\s\S]*?)\n?\1\s*$/) || reply.match(/(`{3,})[^\n]*\n([\s\S]*?)\n?\1/);
  return fenced ? fenced[2] : reply.replace(/^\n+|\s+$/g, '');
}

module.exports = { program, info, models, chat, code };
