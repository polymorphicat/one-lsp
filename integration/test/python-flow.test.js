const { test } = require('node:test');
const assert = require('node:assert/strict');
const { fixture, apply } = require('./edit-fixture');

const source = `def select(flag, column):
    if flag:
        lookup_class = column.get_lookup("left")
        result = lookup_class(column)
    else:
        lookup_class = column.get_lookup("right")
        result = lookup_class(column)
    return lookup_class(result)

def unrelated(lookup_class):
    return lookup_class()
`;

for (const indexMode of ['onDemand', 'preload']) {
  test('Python reaching assignments and lexical identity ' + indexMode, async t => {
    const file = 'queries.py';
    const l = await fixture(t, { [file]: source }, { indexMode, languages: ['python'] });
    await l.open(file);
    const query = (method, line, character, extra) => l.query(method, file, line, character, extra);
    const positions = result => result.map(({ uri, range }) => {
      assert.equal(uri, l.uri(file));
      return [range.start.line, range.start.character];
    });
    const lookup = async (line, column) => positions(await query('definition', line, column));
    assert.deepEqual(await lookup(3, 17), [[2, 8]]);
    assert.deepEqual(await lookup(6, 17), [[5, 8]]);
    assert.deepEqual(await lookup(7, 11), [[2, 8], [5, 8]]);
    assert.deepEqual(await lookup(10, 11), [[9, 14]]);
    assert.deepEqual(positions(await query('declaration', 6, 17)), [[2, 8]]);
    const refs = includeDeclaration => query('references', 6, 17, { context: { includeDeclaration } });
    const readsAndWrites = [[3, 17], [5, 8], [6, 17], [7, 11]];
    assert.deepEqual(positions(await refs(false)), readsAndWrites);
    assert.deepEqual(positions(await refs(true)), [[2, 8], ...readsAndWrites]);
    const rename = await query('rename', 7, 11, { newName: 'factory' });
    assert.equal(rename.documentChanges.length, 1);
    const [edited] = rename.documentChanges;
    assert.equal(edited.textDocument.uri, l.uri(file));
    const split = source.indexOf('def unrelated');
    assert.equal(apply(source, edited.edits), source.slice(0, split).replaceAll('lookup_class', 'factory') + source.slice(split));

    await l.change(file, 2, source.replace('lookup_class = column.get_lookup("right")', 'other = column.get_lookup("right")'));
    assert.deepEqual(await lookup(6, 17), []);
    await l.change(file, 3, source.replace('result = lookup_class(column)', 'return lookup_class(column)'));
    assert.deepEqual(await lookup(7, 11), [[5, 8]]);
    await l.change(file, 4, source.replace('return lookup_class(result)', 'return undefined_lookup(result)'));
    assert.deepEqual(await lookup(7, 11), []);
    assert.deepEqual(await query('declaration', 7, 11), []);
    await l.change(file, 5, source);
    assert.deepEqual(await lookup(7, 11), [[2, 8], [5, 8]]);
    assert.equal(l.read(file), source);
    await l.stop();
  });
}

for (const indexMode of ['onDemand', 'preload']) {
  test('Python captures, nonlocal writes and loop exits ' + indexMode, async t => {
    const file = 'cells.py';
    const source = `def choose(items, ctx, left, right):
    for flag in items:
        with ctx:
            if flag:
                cell = left
                continue
            cell = right
            cell()
    else:
        cell = left
    def update():
        nonlocal cell
        cell = right
        return cell()
    def independent(cell):
        return lambda cell=cell: cell()
    return update()
`;
    const l = await fixture(t, { [file]: source }, { indexMode, languages: ['python'] });
    await l.open(file);
    const query = (method, line, character, extra) => l.query(method, file, line, character, extra);
    const sites = result => result.map(({ uri, range }) => {
      assert.equal(uri, l.uri(file));
      return [range.start.line, range.start.character];
    });
    assert.deepEqual(sites(await query('definition', 7, 12)), [[6, 12]]);
    assert.deepEqual(sites(await query('definition', 13, 15)), [[12, 8]]);
    assert.deepEqual(sites(await query('declaration', 13, 15)), [[4, 16]]);
    assert.deepEqual(sites(await query('definition', 15, 27)), [[14, 20]]);
    assert.deepEqual(sites(await query('definition', 15, 33)), [[15, 22]]);
    const both = [[4, 16], [6, 12], [7, 12], [9, 8], [11, 17], [12, 8], [13, 15]];
    for (const includeDeclaration of [true, false]) {
      const result = await query('references', 13, 15, { context: { includeDeclaration } });
      assert.deepEqual(sites(result), includeDeclaration ? both : both.slice(1));
    }
    const rename = await query('rename', 13, 15, { newName: 'maker' });
    assert.equal(rename.documentChanges.length, 1);
    const split = source.indexOf('def independent');
    assert.equal(apply(source, rename.documentChanges[0].edits),
      source.slice(0, split).replaceAll('cell', 'maker') + source.slice(split));

    await l.change(file, 2, source.replace('nonlocal cell', 'pass'));
    assert.deepEqual(sites(await query('declaration', 13, 15)), [[12, 8]]);
    assert.deepEqual(sites(await query('references', 13, 15, { context: { includeDeclaration: true } })),
      [[12, 8], [13, 15]]);
    await l.change(file, 3, source);
    assert.deepEqual(sites(await query('declaration', 13, 15)), [[4, 16]]);
    await l.stop();
  });
}
