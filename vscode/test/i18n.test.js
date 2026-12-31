const { test } = require('node:test');
const assert = require('node:assert/strict');
const { translator } = require('../i18n');
const english = require('../package.nls.json');
const manifest = require('../package.json');

const locales = {
  'zh-cn': ['zh-CN', 'zh', 'zh-Hans-SG', 'zh-TW'],
  es: ['es', 'es-MX'],
  'pt-br': ['pt-BR', 'pt', 'pt_PT'],
  ja: ['ja', 'ja-JP'],
  de: ['de', 'de-AT'],
};

test('VS Code localizes every command, trust message and configuration description before activation', () => {
  function check(value) {
    assert.match(value, /^%[^%]+%$/);
    assert.ok(english[value.slice(1, -1)], value);
  }
  check(manifest.description);
  check(manifest.capabilities.untrustedWorkspaces.description);
  for (const command of manifest.contributes.commands) check(command.title);
  const settings = manifest.contributes.configuration.properties;
  for (const setting of Object.values(settings)) check(setting.description);
  check(settings['one-lsp.goBuild'].properties.goWork.description);
  for (const label of settings['one-lsp.indexMode'].enumDescriptions) check(label);
});

test('each UI locale has the full catalog and preserves all substitution values', () => {
  const placeholders = text => (text.match(/\{\d+\}/g) || []).sort();
  for (const [locale, variants] of Object.entries(locales)) {
    const messages = require('../package.nls.' + locale + '.json');
    assert.deepEqual(Object.keys(messages).sort(), Object.keys(english).sort(), locale);
    for (const [key, value] of Object.entries(messages)) {
      assert.ok(value.trim(), locale + ' ' + key);
      assert.deepEqual(placeholders(value), placeholders(english[key]), locale + ' ' + key);
    }
    for (const variant of variants) {
      const t = translator(variant);
      for (const [key, value] of Object.entries(messages)) assert.equal(t(key), value, variant + ' ' + key);
    }
  }
});

test('unsupported locales use English and workspace strings are never evaluated as templates', () => {
  for (const language of [undefined, '', 'en-GB', 'unknown', 'constructor', '../../private']) {
    const t = translator(language);
    assert.equal(t('state.starting'), 'Starting');
    assert.equal(t('action.reviewRpc', 'trial-$&-{0}'), 'Review this draft and merge it into trial-$&-{0}/.one-lsp/rpc-bindings.json.');
  }
  assert.match(translator('ja-JP')('index.failures', 3), /^3 件/);
});
