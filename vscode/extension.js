const vscode = require('vscode');
const crypto = require('crypto');
const client = require('./client');

const MODEL = 'joypad'; // means: whichever model is chosen in the app

/** @param {vscode.ExtensionContext} context */
function activate(context) {
  const bin = () => client.program(vscode.workspace.getConfiguration('joypad').get('path'));
  const chosen = () => context.globalState.get('model', MODEL);

  const status = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Right, 90);
  status.command = 'joypad.model';
  status.show();

  // connect returns a usable API, offering to start one if none is running.
  async function connect(quiet) {
    const api = await client.info(bin());
    if (api.running) return api;
    if (quiet) return undefined;
    const yes = 'Start Serving';
    if (await vscode.window.showInformationMessage('Your local models are not being served.', yes) !== yes) return undefined;
    return start();
  }

  async function start() {
    let api = await client.info(bin());
    if (api.running) return api;
    const terminal = vscode.window.createTerminal({ name: 'Joypad', shellPath: bin(), shellArgs: ['serve'], iconPath: new vscode.ThemeIcon('server') });
    terminal.show(true);
    for (let i = 0; i < 40 && terminal.exitStatus === undefined; i++) {
      await new Promise((r) => setTimeout(r, 500));
      api = await client.info(bin());
      if (api.running) { refresh(); return api; }
    }
    throw new Error('Joypad did not start. The Joypad terminal says why.');
  }

  async function refresh() {
    let list = [];
    try {
      const api = await connect(true);
      if (api) list = await client.models(api);
      const id = chosen();
      const m = id === MODEL ? list.find((x) => x.current) : list.find((x) => x.id === id);
      status.text = api ? `$(server-process) ${m ? m.name : 'choose a model'}` : '$(debug-disconnect) Joypad';
      status.tooltip = api ? 'Local model. Click to choose another.' : 'Local models are not being served. Click to start.';
    } catch (e) {
      status.text = '$(warning) Joypad';
      status.tooltip = e.message;
    }
    view.post({ type: 'model', name: status.text.replace(/^\$\([\w-]+\) /, '') });
    return list;
  }

  const guard = (fn) => async (...args) => {
    try { return await fn(...args); } catch (e) {
      if (e.name !== 'AbortError') vscode.window.showErrorMessage(`Joypad: ${e.message}`);
    }
  };

  async function choose() {
    const api = await connect();
    if (!api) return;
    const list = await client.models(api);
    const current = list.find((m) => m.current);
    const items = [{ label: 'Same as in the app', description: current ? current.name : 'none chosen', id: MODEL },
      ...list.map((m) => ({ label: m.name, description: m.loaded ? 'loaded' : '', id: m.id }))];
    const pick = await vscode.window.showQuickPick(items, { title: 'Model', placeHolder: 'The model loads on first use' });
    if (pick) await context.globalState.update('model', pick.id);
    await refresh();
  }

  const view = new ChatView(context, connect, chosen);
  view.onReady = refresh;
  const replaced = new Map(); // proposed texts, shown by the diff view

  async function edit(instruction) {
    const editor = vscode.window.activeTextEditor;
    if (!editor || editor.selection.isEmpty) throw new Error('select the code to change first');
    const { document, selection } = editor;
    const range = new vscode.Range(selection.start, selection.end);
    const version = document.version;
    const old = document.getText(range);
    const want = typeof instruction === 'string' ? instruction : await vscode.window.showInputBox({ title: 'Edit selection', prompt: 'What should change?', placeHolder: 'for example: handle empty input' });
    if (!want) return;
    const api = await connect();
    if (!api) return;
    const reply = await vscode.window.withProgress({ location: vscode.ProgressLocation.Notification, title: 'Joypad is editing', cancellable: true }, (progress, token) => {
      const stop = new AbortController();
      token.onCancellationRequested(() => stop.abort());
      let n = 0;
      return client.chat(api, {
        model: chosen(), temperature: 0.2, chat_template_kwargs: { enable_thinking: false },
        messages: [
          { role: 'system', content: 'You edit code. Reply with the complete new version of the code you are given and nothing else: no explanation. Keep its indentation, and keep everything the request does not mention.' },
          { role: 'user', content: `File: ${vscode.workspace.asRelativePath(document.uri)}\nLanguage: ${document.languageId}\n\n\`\`\`\n${old}\n\`\`\`\n\nRequest: ${want}` },
        ],
      }, stop.signal, (d) => { if (d.text) progress.report({ message: `${n += d.text.length} characters` }); });
    });
    let text = client.code(reply);
    if (!text.trim()) throw new Error('the model returned nothing');
    if (old.endsWith('\n') && !text.endsWith('\n')) text += '\n';
    if (text === old) { vscode.window.showInformationMessage('The model suggested no change.'); return; }

    const whole = document.getText();
    const from = document.offsetAt(range.start), to = document.offsetAt(range.end);
    const uri = vscode.Uri.from({ scheme: 'joypad', path: document.uri.path, query: crypto.randomUUID() });
    replaced.set(uri.toString(), whole.slice(0, from) + text + whole.slice(to));
    await vscode.commands.executeCommand('vscode.diff', document.uri, uri, 'Suggested change', { preview: true });
    const apply = 'Apply';
    const answer = await vscode.window.showInformationMessage('Apply the change from your local model?', apply, 'Discard');
    for (const group of vscode.window.tabGroups.all) {
      for (const tab of group.tabs) {
        if (tab.input instanceof vscode.TabInputTextDiff && tab.input.modified.toString() === uri.toString()) await vscode.window.tabGroups.close(tab);
      }
    }
    replaced.delete(uri.toString());
    if (answer !== apply) return;
    if (document.isClosed || document.version !== version) throw new Error('the file changed in the meantime, so nothing was applied');
    const change = new vscode.WorkspaceEdit();
    change.replace(document.uri, range, text);
    if (!await vscode.workspace.applyEdit(change)) throw new Error('the change could not be applied');
  }

  context.subscriptions.push(
    status,
    vscode.window.registerWebviewViewProvider('joypad.chat', view, { webviewOptions: { retainContextWhenHidden: true } }),
    vscode.workspace.registerTextDocumentContentProvider('joypad', { provideTextDocumentContent: (uri) => replaced.get(uri.toString()) ?? '' }),
    vscode.commands.registerCommand('joypad.model', guard(choose)),
    vscode.commands.registerCommand('joypad.start', guard(async () => { await start(); })),
    vscode.commands.registerCommand('joypad.clear', () => view.clear()),
    vscode.commands.registerCommand('joypad.edit', guard(edit)),
    vscode.commands.registerCommand('joypad.ask', guard(async () => {
      await vscode.commands.executeCommand('joypad.chat.focus');
      view.post({ type: 'attach' });
    })),
    vscode.window.onDidChangeTextEditorSelection(() => view.selection()),
    vscode.window.onDidChangeActiveTextEditor(() => view.selection()),
    vscode.window.onDidChangeWindowState((s) => { if (s.focused) refresh(); }),
  );
  refresh();
  return { view, refresh }; // for the tests
}

// ChatView is the chat in the side bar.
class ChatView {
  constructor(context, connect, chosen) {
    Object.assign(this, { context, connect, chosen, messages: [], editor: undefined });
  }

  resolveWebviewView(panel) {
    const { webview } = panel;
    this.panel = panel;
    const media = vscode.Uri.joinPath(this.context.extensionUri, 'media');
    webview.options = { enableScripts: true, localResourceRoots: [media] };
    const file = (name) => webview.asWebviewUri(vscode.Uri.joinPath(media, name));
    webview.html = `<!doctype html><html><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src ${webview.cspSource}; script-src ${webview.cspSource}">
<link rel="stylesheet" href="${file('view.css')}"></head><body>
<main id="log" aria-live="polite"><p class="empty">Ask your local model anything. Select code in the editor to include it.</p></main>
<form id="form"><label id="with"><input type="checkbox" id="include" checked> <span id="what"></span></label>
<textarea id="input" rows="3" placeholder="Ask a question" aria-label="Message"></textarea>
<div class="row"><button type="button" id="model" title="Choose a model"></button><button id="send">Send</button></div></form>
<script src="${file('view.js')}"></script></body></html>`;
    webview.onDidReceiveMessage((m) => this.receive(m));
    panel.onDidDispose(() => { this.panel = undefined; this.stop?.abort(); });
  }

  post(m) { this.panel?.webview.postMessage(m); }

  selection() {
    const e = vscode.window.activeTextEditor;
    if (e && e.document.uri.scheme !== 'joypad') this.editor = e;
    const s = this.editor?.selection;
    const text = s && !s.isEmpty ? `${vscode.workspace.asRelativePath(this.editor.document.uri)}, lines ${s.start.line + 1} to ${s.end.line + 1}` : '';
    this.post({ type: 'selection', text });
  }

  clear() {
    this.stop?.abort();
    this.messages = [];
    this.post({ type: 'clear' });
  }

  async receive(m) {
    switch (m.type) {
      case 'ready': this.selection(); this.onReady?.(); break;
      case 'send': await this.send(m.text, m.include); break;
      case 'stop': this.stop?.abort(); break;
      case 'model': vscode.commands.executeCommand('joypad.model'); break;
      case 'copy': vscode.env.clipboard.writeText(m.text); break;
      case 'insert': {
        const e = this.editor;
        if (e && !e.document.isClosed) e.edit((b) => b.replace(e.selection, m.text));
        break;
      }
    }
  }

  async send(text, include) {
    if (this.stop) return;
    const stop = this.stop = new AbortController();
    let content = text;
    const e = this.editor;
    if (include && e && !e.selection.isEmpty) {
      content = `From ${vscode.workspace.asRelativePath(e.document.uri)}:\n\`\`\`${e.document.languageId}\n${e.document.getText(e.selection)}\n\`\`\`\n\n${text}`;
    }
    const mine = this.messages;
    mine.push({ role: 'user', content });
    let reply = '';
    let error;
    this.post({ type: 'start' });
    try {
      const api = await this.connect();
      if (!api) throw new Error('not connected');
      await client.chat(api, { model: this.chosen(), messages: mine }, stop.signal, (d) => {
        reply += d.text ?? '';
        if (mine === this.messages) this.post({ type: 'delta', ...d });
      });
    } catch (err) {
      if (err.name !== 'AbortError') error = err.cause?.code === 'ECONNREFUSED' ? 'Joypad stopped serving.' : err.message;
    }
    this.stop = undefined;
    if (reply) mine.push({ role: 'assistant', content: reply }); else mine.pop();
    if (mine === this.messages) this.post({ type: 'end', error, retry: reply ? undefined : text });
  }
}

module.exports = { activate, deactivate() {} };
