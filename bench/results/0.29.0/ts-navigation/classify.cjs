'use strict';

// Offline review of native-only local reference starts in the two paired samples.
// Run make_report.py first for the complete integrity and exact-range checks.
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const ts = require('typescript');

const sha = bytes => crypto.createHash('sha256').update(bytes).digest('hex');
const key = loc => loc.join(':');
const pos = ({path, line, character}) => key([path, line, character]);
const read = name => fs.readFileSync(name);
const result = JSON.parse(read(path.join(__dirname, 'result.json')));

function classifyWith(root) {
    const config = path.join(root, 'src', 'tsconfig.json');
    const raw = ts.readConfigFile(config, ts.sys.readFile);
    assert(!raw.error);
    const cfg = ts.parseJsonConfigFileContent(raw.config, ts.sys, path.dirname(config), {}, config);
    assert.equal(cfg.errors.length, 0);
    const program = ts.createProgram(cfg.fileNames, cfg.options);
    const checker = program.getTypeChecker();

    function matchesTarget(decl, target) {
        if (!decl.name) return false;
        const sf = decl.getSourceFile();
        const p = sf.getLineAndCharacterOfPosition(decl.name.getStart(sf));
        return pos({path: path.relative(root, sf.fileName), ...p}) === target;
    }

    return function classify(loc, query) {
        const [file, line, character] = loc;
        const sf = program.getSourceFile(path.resolve(root, file));
        assert(sf);
        const token = ts.getTokenAtPosition(sf, sf.getPositionOfLineAndCharacter(line, character));
        assert.deepEqual(sf.getLineAndCharacterOfPosition(token.getStart(sf)), {line, character});
        const target = pos(query.definition);
        if (key(loc) === target) {
            assert(ts.isDeclarationName(token));
            assert([query.symbol, '$' + query.symbol].includes(token.getText(sf)));
            return 'plannedDeclaration';
        }
        assert.equal(token.getText(sf), query.symbol);
        if (ts.isDeclarationName(token)) return 'otherDeclaration';
        let symbol = checker.getSymbolAtLocation(token);
        if (symbol && symbol.flags & ts.SymbolFlags.Alias) symbol = checker.getAliasedSymbol(symbol);
        const declarations = (symbol?.declarations || []).filter(decl => decl.name);
        if (!declarations.length) return 'unresolved';
        if (!declarations.some(d => matchesTarget(d, target))) return 'otherDeclarationTarget';
        return ts.isJSDocNameReference(token.parent) ? 'jsDocLink' : 'sameDeclarationTarget';
    };
}

function locations(dir, file, digest) {
    const record = JSON.parse(zlib.gunzipSync(read(path.join(dir, file))));
    assert.equal(record.planSha256, digest);
    assert.equal(record.replies.length, 100);
    return record;
}

function sample(out, name, id, classify) {
    const bytes = read(path.resolve(__dirname, '../../../accuracy', name, 'ts.json'));
    const plan = JSON.parse(bytes);
    assert.equal(plan.revision, 'f1a4fb101478ce6ec82fe9627c43efbf9e98c813');
    assert.equal(plan.queries.length, 100);
    const digest = sha(bytes);
    const first = [];
    const totals = {shared: 0, oneOnly: 0, nativeOnly: 0, externalNative: 0};
    for (let trial = 0; trial < 3; trial++) {
        const base = path.join(out, 'serial', String(trial + 1), name);
        const one = locations(base, 'after/raw/ts-one.json.gz', digest);
        const native = locations(base, 'native/raw/ts-native.json.gz', digest);
        assert.equal(one.sourceSha256, native.sourceSha256);
        assert.equal(one.server.sha256, result.currentSha256);
        for (const [i, q] of plan.queries.entries()) {
            const a = one.replies[i].references;
            const b = native.replies[i].references;
            const left = new Set(a.locations.map(key));
            const right = new Set(b.locations.map(key));
            const stats = result.serialChecks[id][trial][i];
            const named = Object.fromEntries(result.serialFields.map((k, j) => [k, stats[j]]));
            assert.equal(left.size, a.locations.length);
            assert.equal(right.size, b.locations.length);
            assert.equal(left.size, named.current);
            assert.equal(right.size, named.native);
            assert.equal(a.external, 0);
            assert.equal(b.external, named.nativeExternal);
            const extra = b.locations.filter(loc => !left.has(key(loc)));
            assert.equal(right.size - extra.length, named.shared);
            const fingerprint = sha(JSON.stringify([a.locations, b.locations, b.external]));
            if (trial > 0) {
                assert.equal(fingerprint, first[i]);
                continue;
            }
            first.push(fingerprint);
            totals.shared += named.shared;
            totals.oneOnly += left.size - named.shared;
            totals.nativeOnly += extra.length;
            totals.externalNative += b.external;
            for (const loc of extra) {
                const kind = classify(loc, q);
                totals[kind] = (totals[kind] || 0) + 1;
            }
        }
    }
    assert.equal(totals.plannedDeclaration * 3, result.agreement[id].missingDeclaration);
    return totals;
}

const [root, out] = process.argv.slice(2);
assert(root && out, 'Pass the VS Code checkout and the benchmark output directory');
assert.equal(ts.version, '5.9.3');
const classify = classifyWith(path.resolve(root));
const counts = {
    A: sample(out, 'plans', 'A', classify),
    B: sample(out, 'second', 'B', classify),
};
console.log(JSON.stringify(counts, null, 2));
