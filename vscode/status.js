const { basename } = require('node:path');

const { translator } = require('./i18n');

const states = {
  starting: 'loading~spin',
  stopped: 'debug-stop',
  offline: 'warning',
  idle: 'circle-outline',
  unsupported: 'circle-slash',
  source: 'library',
  signature: 'library',
  gradleReference: 'library',
  config: 'settings-gear',
  pending: 'sync~spin',
  parsed: 'check',
  partial: 'warning',
  excluded: 'exclude',
  failed: 'error',
};

const indexLabels = {
  go: 'Go', kotlin: 'Kotlin', java: 'Java', gradleKts: 'Gradle KTS', typescript: 'TypeScript',
  javascript: 'JavaScript', python: 'Python', c: 'C', cpp: 'C++', rust: 'Rust', csharp: 'C#',
  php: 'PHP', shellscript: 'Shell', scala: 'Scala / sbt', jvmBuild: 'Maven / Gradle', cmake: 'CMake', buildInputs: 'buildInputs',
};

function indexLanguage(doc) {
  if (doc?.uri.scheme !== 'file') return;
  const name = basename(doc.fileName);
  if (['Cargo.toml', 'Cargo.lock', 'tsconfig.json', 'jsconfig.json'].includes(name)) return 'buildInputs';
  if (name.endsWith('.kts') && name !== 'gradle.kts' && !name.endsWith('.gradle.kts')) return 'kotlin';
  if (name.endsWith('.scala') || name.endsWith('.sbt')) return 'scala';
  if (name === 'pom.xml' || name.endsWith('.gradle')) return 'jvmBuild';
  if (name === 'CMakeLists.txt' || name.endsWith('.cmake')) return 'cmake';
  if (doc.uri.path?.endsWith('/gradle/libs.versions.toml') || name === 'gradle.kts' || name.endsWith('.gradle.kts')) return 'gradleKts';
  if (doc.languageId === 'typescriptreact') return 'typescript';
  if (doc.languageId === 'javascriptreact') return 'javascript';
  if (name.endsWith('.h')) return 'c';
  if (Object.hasOwn(indexLabels, doc.languageId)) return doc.languageId;
}

function formatSize(bytes) {
  if (bytes < 1024) return bytes + ' B';
  const [scale, unit] = bytes >= 1048576 ? [1048576, ' MiB'] : [1024, ' KiB'];
  return (bytes / scale).toFixed(1) + unit;
}

function estimatedSize(bytes) {
  return '≈' + formatSize(bytes);
}

function cacheDetails(t, cache, startupMs) {
  if (!cache) return [];
  const lines = [];
  if (startupMs) lines.push(t('cache.startup', startupMs));
  if (!cache.enabled) {
    lines.push(cache.errors ? t('cache.unavailable') : t('cache.disabled'));
    return lines;
  }
  lines.push(t('cache.shared', formatSize(cache.diskBytes), cache.restoreMs));
  for (const [name, { hits, misses }] of [[t('cache.sources'), cache.files], ['JAR', cache.archives]]) {
    const total = hits + misses;
    if (total) lines.push(t('cache.hits', name, hits, total, Math.round(100 * hits / total), misses));
  }
  if (cache.errors) lines.push(t('cache.errors', cache.errors));
  return lines;
}

function progressText(t, progress) {
  const { phase, done, total, root, roots } = progress;
  const prefix = roots > 1 ? t('progress.folder', root, roots) + ' · ' : '';
  const key = ['dependencies', 'download', 'jars', 'discover', 'sources', 'loading', 'expanding'].includes(phase)
    ? phase : 'other';
  return prefix + t('progress.' + key, done, total);
}

function createStatus(vscode, client, State, languages) {
  const t = translator(vscode.env?.language);
  const languageLabel = key => key === 'buildInputs' ? t('index.buildInputs') : indexLabels[key];
  const selectedLanguage = doc => {
    const key = indexLanguage(doc);
    if (key === 'buildInputs') {
      const inputs = basename(doc.fileName).startsWith('Cargo.') ? ['rust'] : ['typescript', 'javascript'];
      return inputs.some(id => languages.includes(id)) ? key : undefined;
    }
    if (key === 'jvmBuild' && languages.some(id => ['java','kotlin','scala'].includes(id))) return key;
    if (key === 'cmake' && (languages.includes('c') || languages.includes('cpp'))) return key;
    if (key === 'c' && doc.fileName.endsWith('.h') && languages.includes('cpp')) return key;
    if (languages.includes(key === 'gradleKts' ? 'kotlin' : key)) return key;
  };
  const { window, workspace, commands, extensions } = vscode;
  const item = window.createStatusBarItem('one-lsp.status', vscode.StatusBarAlignment.Right, 90);
  item.name = 'One LSP';
  item.command = 'one-lsp.showStatus';
  let running = false, disposed = false, busy = false, again = false;
  let generation = 0, timer, progress, stats;
  let state = 'starting';
  let mode, lastSeq = 0;

  // Status responses can arrive after newer notifications on the same connection.
  function accept(update) {
    if (!mode) return true;
    if (!Number.isSafeInteger(update.seq) || update.seq <= lastSeq || update.indexMode !== mode) return false;
    lastSeq = update.seq;
    return true;
  }

  function render() {
    const doc = window.activeTextEditor?.document;
    const icon = states[state];
    const label = t('state.' + state);
    const reason = t('reason.' + state);
    const detail = [doc && basename(doc.fileName) + '  ·  ' + doc.languageId, reason].filter(Boolean);
    const parts = ['$(' + (progress ? 'sync~spin' : icon) + ') One LSP', label];
    const strategy = stats && mode && t('index.' + mode);
    if (strategy && Number.isInteger(stats.loaded) && Number.isInteger(stats.discovered)) {
      const count = stats.loaded + '/' + stats.discovered;
      const coverage = ['partial', 'complete', 'incomplete'].includes(stats.coverage) ? stats.coverage : 'unknown';
      const scope = t('coverage.' + coverage);
      parts.push(strategy + (progress ? '' : ' ' + count) + (stats.failed ? ' · ' + t('index.failed', stats.failed) : ''));
      detail.push(t('index.strategy', strategy, scope, count));
      if (stats.failed) detail.push(t('index.failures', stats.failed));
      if (stats.coverage === 'partial') detail.push(t('index.more'));
    }
    if (progress) {
      const text = progressText(t, progress);
      parts.push(text);
      detail.push(t('index.updating', text));
    } else if (Number.isInteger(stats?.files)) {
      parts.push(t('index.count', stats.files));
    }
    if (stats) {
      const rss = stats.memoryKind === 'rss';
      const mib = Number.isFinite(stats.memoryBytes) && (stats.memoryBytes / 1048576).toFixed(1) + ' MiB';
      const memory = stats.indexMemory;
      const active = selectedLanguage(doc);
      if (!progress && memory?.[active]?.estimatedBytes) {
        parts.push(languageLabel(active) + ' ' + estimatedSize(memory[active].estimatedBytes));
      }
      if (mib) parts.push((rss ? 'RSS' : t('memory.go')) + ' ' + mib);
      if (stats.version !== undefined && doc) {
        detail.push(t('index.versions', doc.version, stats.version));
      }
      if (Number.isInteger(stats.files) && Number.isInteger(stats.jars)) detail.push(t('index.totals', stats.files, stats.jars));
      if (stats.serverVersion) detail.push(t('index.server', stats.serverVersion));
      if (mib && stats.pid) detail.push(t('memory.process', stats.pid, t(rss ? 'memory.rss' : 'memory.heap'), mib));
      if (stats.rustHeapBytes) detail.push(t('rust.heap', formatSize(stats.rustHeapBytes)));
      if (stats.rustAnalysis) {
        const { files, sourceBytes, limitation, borrowCheck } = stats.rustAnalysis;
        detail.push(t('rust.analyzer', files, formatSize(sourceBytes)));
        if (['pending', 'rustc', 'incomplete', 'unavailable', 'unsupportedInput'].includes(borrowCheck)) {
          detail.push(t('rust.borrow', t('rust.' + borrowCheck)));
        }
        if (limitation) detail.push(t('rust.limited', limitation));
      }
      if (stats.sharedIndex) {
        const { residentFiles, sessionFiles, reuseHits } = stats.sharedIndex;
        detail.push(t('memory.shared', residentFiles, sessionFiles, reuseHits));
      }
      if (stats.cache && !progress) detail.push('', ...cacheDetails(t, stats.cache, stats.startupMs));
      if (memory) {
        detail.push('', t('memory.estimate'));
        for (const key of Object.keys(indexLabels)) {
          const entry = memory[key];
          if (!entry?.files && !entry?.estimatedBytes) continue;
          detail.push(t('memory.language', languageLabel(key), entry.files, estimatedSize(entry.estimatedBytes)));
        }
        if (memory.jvmSharedBytes) detail.push(t('memory.jvm', estimatedSize(memory.jvmSharedBytes)));
        detail.push(t('memory.explain'));
      }
    }
    if (selectedLanguage(doc) === 'go') {
      if (extensions.getExtension('golang.go')?.isActive) {
        detail.push(t('go.active'));
      } else {
        detail.push(t('go.inactive'));
      }
    }
    item.text = parts.join(' · ');
    item.tooltip = detail.join('\n');
    item.accessibilityInformation = { label: 'One LSP · ' + label + '\n' + item.tooltip };
    item.show();
  }

  function classify() {
    const doc = window.activeTextEditor?.document;
    if (!doc) return 'idle';
    if (doc.uri.scheme === 'one-lsp') {
      if (doc.uri.path?.startsWith('/gradle-api/')) return 'gradleReference';
      return doc.uri.path?.startsWith('/sources/') ? 'source' : 'signature';
    }
    return selectedLanguage(doc) ? 'pending' : 'unsupported';
  }

  function schedule(ms) {
    clearTimeout(timer);
    if (running && !progress && !disposed) timer = setTimeout(refresh, ms);
  }

  // Only trust an acknowledgment for the editor and version that requested it.
  // At most one status request is queued behind an expensive server operation.
  async function refresh(recover = false) {
    if (!running || disposed || (progress && !recover)) return;
    if (busy) { again = true; return; }
    busy = true;
    const doc = window.activeTextEditor?.document;
    const version = doc?.version;
    const ticket = generation;
    const current = () => ticket === generation && !disposed &&
      doc === window.activeTextEditor?.document && version === doc?.version;
    const selected = classify();
    const uri = selected === 'pending' || doc?.uri.scheme === 'one-lsp' ? doc.uri.toString() : '';
    try {
      const result = await client.sendRequest('oneLsp/status', { textDocument: { uri } });
      if (!current() || !accept(result)) return;
      // Synchronous indexing runs on the ordered session worker. A
      // response after the scan also recovers a missed ready notification.
      if (recover && progress?.phase !== 'download') progress = undefined;
      stats = result;
      state = selected;
      if (selected === 'pending') {
        state = result.version === version || result.state === 'unsupported' ? result.state : 'pending';
      }
      if (state === 'parsed' && selectedLanguage(doc) === 'buildInputs') state = 'config';
      if (!Object.hasOwn(states, state)) state = 'offline';
      render();
    } catch {
      if (!current()) return;
      stats = undefined;
      state = 'offline';
      render();
    } finally {
      busy = false;
      if (again) schedule(0);
      again = false;
    }
  }

  function changed() {
    generation++;
    if (!running) return;
    state = classify();
    // Keep workspace totals but discard the last document's acknowledgment.
    if (stats) stats = { ...stats, version: undefined };
    render();
    schedule(140);
  }

  const listeners = [
    client.onDidChangeState(({ newState }) => {
      generation++;
      running = newState === State.Running;
      stats = progress = undefined;
      lastSeq = 0;
      const caps = client.initializeResult?.capabilities?.experimental;
      mode = running && caps?.oneLspIndexStatus === true && caps.indexStatusVersion === 1 &&
        ['onDemand', 'preload'].includes(caps.indexMode) ? caps.indexMode : undefined;
      state = running ? classify() : newState === State.Starting ? 'starting' : 'stopped';
      render();
      schedule(100);
    }),
    client.onNotification('oneLsp/indexProgress', update => {
      if (!running || !accept(update)) return;
      generation++;
      stats = update;
      progress = update.phase === 'ready' ? undefined : update;
      render();
      if (!progress) schedule(50);
    }),
    window.onDidChangeActiveTextEditor(changed),
    workspace.onDidChangeTextDocument(e => {
      if (e.document === window.activeTextEditor?.document && e.contentChanges.length) changed();
    }),
    window.onDidChangeWindowState(e => { if (e.focused) schedule(0); }),
    commands.registerCommand('one-lsp.showStatus', async () => {
      const goActive = selectedLanguage(window.activeTextEditor?.document) === 'go' && extensions.getExtension('golang.go')?.isActive;
      const viewGo = t('go.view');
      const actions = goActive ? [viewGo] : [];
      const choice = await window.showInformationMessage('One LSP', { modal: true, detail: item.tooltip }, ...actions);
      if (choice === viewGo) {
        await commands.executeCommand('workbench.extensions.search', '@id:golang.go');
      }
    }),
  ];
  render();
  const poll = setInterval(() => {
    if (window.state.focused && !busy) refresh(true);
  }, 4000);
  return { dispose() {
    disposed = true;
    clearTimeout(timer);
    clearInterval(poll);
    for (const listener of listeners) listener.dispose();
    item.dispose();
  } };
}

module.exports = { createStatus };
