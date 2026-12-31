// VS Code reads the same catalog when it resolves %keys% in package.json.
// Match the UI language per extension host, never the shared server's locale.
const english = require('./package.nls.json');
const locales = { zh: 'zh-cn', es: 'es', pt: 'pt-br', ja: 'ja', de: 'de' };

function translator(language) {
  const base = typeof language === 'string' ? language.toLowerCase().split(/[-_]/, 1)[0] : '';
  const local = Object.hasOwn(locales, base) ? require('./package.nls.' + locales[base] + '.json') : english;
  return function t(key, ...args) {
    const message = Object.hasOwn(local, key) ? local[key] : english[key];
    // Insert each value once. Paths, diagnostics and workspace names can
    // contain dollar signs and placeholder-like text.
    return args.length ? message.replace(/\{(\d+)\}/g, (_, index) => args[index]) : message;
  };
}

module.exports = { translator };
