import { test } from 'node:test';
import assert from 'node:assert/strict';
import { moduleIdOf, epicOf, areaOf, domainGroupIdOf, groupDocs, matchesDoc, isOpen, groupKeys, readPrefs, writePrefs } from './docgroups.js';

const initiatives = [
	{ id: 'ini-pos', name: 'POS' },
	{ id: 'ini-fin', name: 'Finance' }
];
const projects = [
	{ id: 'ep-backend', name: 'POS backend', initiativeId: 'ini-pos' },
	{ id: 'ep-core', name: 'Core accounting', initiativeId: 'ini-fin' }
];
const issues = [{ id: 'is-245', key: 'BIZ-245', projectId: 'ep-backend' }];
const DOMAIN = 'g-domain';
const lb = (name, groupId = DOMAIN) => ({ id: 'l-' + name, groupId, name, color: '#000' });
const ctx = { initiatives, projects, issues, domainGroupId: DOMAIN };

const doc = (id, extra = {}) => ({
	id,
	title: id,
	type: 'change',
	author: 'ai',
	initiativeId: null,
	projectId: null,
	issueId: null,
	labels: [],
	updatedAt: '2026-11-01T00:00:00Z',
	...extra
});

test('module comes from the document, else its epic, else its issue epic', () => {
	assert.equal(moduleIdOf(doc('a', { initiativeId: 'ini-fin' }), ctx), 'ini-fin');
	assert.equal(moduleIdOf(doc('b', { projectId: 'ep-core' }), ctx), 'ini-fin');
	assert.equal(moduleIdOf(doc('c', { issueId: 'is-245' }), ctx), 'ini-pos');
	assert.equal(moduleIdOf(doc('d', { issueId: 'unknown' }), ctx), '');
	assert.equal(moduleIdOf(doc('e'), ctx), '');
});

test('area is the label in the domain group only', () => {
	assert.equal(areaOf(doc('a', { labels: [lb('docs', 'g-type'), lb('Accounting')] }), DOMAIN).name, 'Accounting');
	assert.equal(areaOf(doc('b', { labels: [lb('docs', 'g-type')] }), DOMAIN), null);
	assert.equal(areaOf(doc('c', { labels: [lb('Accounting')] }), ''), null);
});

test('issue → epic → initiative lands under POS › Purchase & stock', () => {
	const g = groupDocs([doc('x', { issueId: 'is-245', labels: [lb('Purchase & stock')] })], ctx);
	assert.equal(g.length, 1);
	assert.equal(g[0].name, 'POS');
	assert.equal(g[0].count, 1);
	assert.equal(g[0].areas[0].name, 'Purchase & stock');
	assert.equal(g[0].areas[0].count, 1);
	assert.deepEqual(g[0].areas[0].docs.map((d) => d.id), ['x']);
});

test('no domain label → No area, placed last; areas A–Z', () => {
	const g = groupDocs(
		[
			doc('n', { initiativeId: 'ini-pos' }),
			doc('p', { initiativeId: 'ini-pos', labels: [lb('Purchase & stock')] }),
			doc('a', { initiativeId: 'ini-pos', labels: [lb('Accounting')] })
		],
		ctx
	);
	assert.deepEqual(g[0].areas.map((a) => a.name), ['Accounting', 'Purchase & stock', 'No area']);
	assert.deepEqual(g[0].areas[2].docs.map((d) => d.id), ['n']);
});

test('modules follow initiative order, No module last', () => {
	const g = groupDocs(
		[doc('none'), doc('fin', { initiativeId: 'ini-fin' }), doc('pos', { initiativeId: 'ini-pos' })],
		ctx
	);
	assert.deepEqual(g.map((m) => m.name), ['POS', 'Finance', 'No module']);
	assert.equal(g[2].id, '');
});

test('overview first in its area, then newest first', () => {
	const area = [lb('Accounting')];
	const g = groupDocs(
		[
			doc('old', { initiativeId: 'ini-fin', labels: area, updatedAt: '2026-10-01T00:00:00Z' }),
			doc('new', { initiativeId: 'ini-fin', labels: area, updatedAt: '2026-11-05T00:00:00Z' }),
			doc('ov', { initiativeId: 'ini-fin', labels: area, type: 'overview', updatedAt: '2026-09-01T00:00:00Z' })
		],
		ctx
	);
	assert.deepEqual(g[0].areas[0].docs.map((d) => d.id), ['ov', 'new', 'old']);
	assert.deepEqual(g[0].overviews, []);
});

test('module-level overviews (no area, or Research & decisions) sit at the top of the module', () => {
	const g = groupDocs(
		[
			doc('plain', { initiativeId: 'ini-pos' }),
			doc('ov-none', { initiativeId: 'ini-pos', type: 'overview' }),
			doc('ov-rd', { initiativeId: 'ini-pos', type: 'overview', labels: [lb('Research & decisions')] }),
			doc('ov-acc', { initiativeId: 'ini-pos', type: 'overview', labels: [lb('Accounting')] })
		],
		ctx
	);
	const m = g[0];
	assert.deepEqual(m.overviews.map((d) => d.id).sort(), ['ov-none', 'ov-rd']);
	assert.equal(m.count, 4);
	// not listed twice: the area keeps only the rest
	assert.deepEqual(m.areas.map((a) => a.name), ['Accounting', 'No area']);
	assert.deepEqual(m.areas[0].docs.map((d) => d.id), ['ov-acc']);
	assert.deepEqual(m.areas[1].docs.map((d) => d.id), ['plain']);
});

test('search matches the title, case-insensitive; type and AI filters still apply', () => {
	const d = doc('t', { title: 'Commercial TAX setup', type: 'decision', author: 'human' });
	assert.equal(matchesDoc(d, { query: 'tax' }), true);
	assert.equal(matchesDoc(d, { query: '  Tax ' }), true);
	assert.equal(matchesDoc(d, { query: 'stock' }), false);
	assert.equal(matchesDoc(d, { type: 'change' }), false);
	assert.equal(matchesDoc(d, { aiOnly: true }), false);
	assert.equal(matchesDoc(d, {}), true);
});

test('a search shows only matching docs, groups without matches are hidden', () => {
	const list = [
		doc('tax', { title: 'Tax rules', initiativeId: 'ini-fin' }),
		doc('imei', { title: 'IMEI life', initiativeId: 'ini-pos' })
	].filter((d) => matchesDoc(d, { query: 'tax' }));
	const g = groupDocs(list, ctx);
	assert.deepEqual(g.map((m) => m.name), ['Finance']);
});

test('isOpen: collapsed keys close a group, a typed search opens everything', () => {
	const collapsed = new Set(['m:ini-pos', 'a:ini-pos:l-Accounting']);
	assert.equal(isOpen('m:ini-pos', collapsed, ''), false);
	assert.equal(isOpen('m:ini-fin', collapsed, ''), true);
	assert.equal(isOpen('a:ini-pos:l-Accounting', collapsed, '   '), false);
	assert.equal(isOpen('m:ini-pos', collapsed, 'tax'), true);
	assert.equal(isOpen('a:ini-pos:l-Accounting', collapsed, 'tax'), true);
});

test('groupKeys lists every module and area key', () => {
	const g = groupDocs([doc('a', { initiativeId: 'ini-pos', labels: [lb('Accounting')] }), doc('b')], ctx);
	assert.deepEqual(groupKeys(g).sort(), ['a::', 'a:ini-pos:l-Accounting', 'm:', 'm:ini-pos'].sort());
});

test('prefs round-trip per workspace and fall back when storage fails', () => {
	const mem = new Map();
	const store = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, String(v)) };
	writePrefs(store, 'ws1', new Set(['m:ini-pos']));
	assert.deepEqual([...readPrefs(store, 'ws1')], ['m:ini-pos']);
	// another workspace is untouched
	assert.equal(readPrefs(store, 'ws2').size, 0);
	// an old saved mode is ignored, its folded groups still load
	mem.set('donewhen.artifacts.prefs.ws4', JSON.stringify({ mode: 'module', collapsed: ['e:ini-pos:ep-core'] }));
	assert.deepEqual([...readPrefs(store, 'ws4')], ['e:ini-pos:ep-core']);
	// broken storage → defaults, everything open; writing does not throw
	const bad = {
		getItem: () => {
			throw new Error('blocked');
		},
		setItem: () => {
			throw new Error('blocked');
		}
	};
	assert.equal(readPrefs(bad, 'ws1').size, 0);
	assert.doesNotThrow(() => writePrefs(bad, 'ws1', new Set()));
	// junk JSON → defaults
	mem.set('donewhen.artifacts.prefs.ws3', '{not json');
	assert.equal(readPrefs(store, 'ws3').size, 0);
	// junk collapsed entries are dropped
	mem.set('donewhen.artifacts.prefs.ws5', JSON.stringify({ collapsed: [1, 'm:x', null] }));
	assert.deepEqual([...readPrefs(store, 'ws5')], ['m:x']);
});

test('domain group must be named domain AND exclusive', () => {
	assert.equal(domainGroupIdOf([{ id: 'g1', name: 'domain', exclusive: false }, { id: 'g2', name: 'Domain', exclusive: true }]), 'g2');
	assert.equal(domainGroupIdOf([{ id: 'g1', name: 'domain', exclusive: false }]), '');
	assert.equal(domainGroupIdOf([{ id: 'g3', name: 'type', exclusive: true }]), '');
	assert.equal(domainGroupIdOf(), '');
});

test('an epic found only in the archived list still gives the module', () => {
	const archived = [{ id: 'ep-old', name: 'Old POS epic', initiativeId: 'ini-pos', archived: true }];
	const g = groupDocs([doc('arch', { projectId: 'ep-old' }), doc('arch-is', { issueId: 'is-old' })], {
		...ctx,
		projects: [...projects, ...archived],
		issues: [...issues, { id: 'is-old', key: 'BIZ-1', projectId: 'ep-old' }]
	});
	assert.deepEqual(g.map((m) => m.name), ['POS']);
	assert.equal(g[0].count, 2);
	// without the archived epic the same docs fall to No module
	assert.deepEqual(groupDocs([doc('arch', { projectId: 'ep-old' })], ctx).map((m) => m.name), ['No module']);
});

test('a non-domain label next to a domain label: the domain label decides the area', () => {
	const labels = [lb('docs', 'g-type'), lb('Purchase & stock'), lb('urgent', 'g-other')];
	const g = groupDocs([doc('mix', { issueId: 'is-245', labels })], ctx);
	assert.equal(g[0].name, 'POS');
	assert.deepEqual(g[0].areas.map((a) => a.name), ['Purchase & stock']);
	assert.equal(g[0].areas[0].key, 'a:ini-pos:l-Purchase & stock');
	// label order does not matter
	const g2 = groupDocs([doc('mix', { issueId: 'is-245', labels: [...labels].reverse() })], ctx);
	assert.deepEqual(g2[0].areas.map((a) => a.name), ['Purchase & stock']);
});

test('epic: the document epic is its own, else its issue epic; else none', () => {
	assert.equal(epicOf(doc('a', { projectId: 'ep-core' }), ctx), 'ep-core');
	assert.equal(epicOf(doc('b', { issueId: 'is-245' }), ctx), 'ep-backend');
	assert.equal(epicOf(doc('c', { issueId: 'unknown' }), ctx), '');
	assert.equal(epicOf(doc('d'), ctx), '');
	// raw lists work like an index
	assert.equal(epicOf(doc('e', { issueId: 'is-245' }), { projects, issues }), 'ep-backend');
});

test('group by epic: project → epic → documents, No epic last, e: keys', () => {
	const g = groupDocs(
		[
			doc('be', { issueId: 'is-245' }),
			doc('core', { projectId: 'ep-core' }),
			doc('loose', { initiativeId: 'ini-pos' })
		],
		{ ...ctx, dimension: 'epic' }
	);
	assert.deepEqual(g.map((m) => m.name), ['POS', 'Finance']);
	// the issue's epic decides the sub-group, not its domain label
	assert.deepEqual(g[0].areas.map((a) => a.name), ['POS backend', 'No epic']);
	assert.deepEqual(g[0].areas.map((a) => a.key), ['e:ini-pos:ep-backend', 'e:ini-pos:']);
	assert.deepEqual(g[0].areas[1].docs.map((d) => d.id), ['loose']);
	assert.deepEqual(g[1].areas.map((a) => a.name), ['Core accounting']);
	assert.deepEqual(g[0].areas[0].docs.map((d) => d.id), ['be']);
});

test('group by epic: an overview with no epic stays at the top of the project', () => {
	const g = groupDocs(
		[
			doc('ov', { initiativeId: 'ini-pos', type: 'overview' }),
			doc('isov', { issueId: 'is-245', type: 'overview' })
		],
		{ ...ctx, dimension: 'epic' }
	);
	assert.deepEqual(g[0].overviews.map((d) => d.id), ['ov']);
	assert.deepEqual(g[0].areas.map((a) => a.name), ['POS backend']);
	assert.deepEqual(g[0].areas[0].docs.map((d) => d.id), ['isov']);
});

test('group by epic: an unknown epic id and epic collapse keys', () => {
	const g = groupDocs([doc('x', { initiativeId: 'ini-pos', projectId: 'ep-gone' })], { ...ctx, dimension: 'epic' });
	assert.deepEqual(g[0].areas.map((a) => a.name), ['Epic']);
	assert.deepEqual(groupKeys(g).sort(), ['e:ini-pos:ep-gone', 'm:ini-pos'].sort());
	assert.equal(isOpen('e:ini-pos:ep-gone', new Set(['e:ini-pos:ep-gone']), ''), false);
	// an area key of the same module does not fold the epic group
	assert.equal(isOpen('e:ini-pos:ep-gone', new Set(['a:ini-pos:l-X']), ''), true);
});

test('prefs keep folded groups only', () => {
	const mem = new Map();
	const store = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, String(v)) };
	writePrefs(store, 'ws9', new Set(['e:ini-pos:ep-core']));
	assert.deepEqual([...readPrefs(store, 'ws9')], ['e:ini-pos:ep-core']);
	assert.equal(JSON.parse(mem.get('donewhen.artifacts.prefs.ws9')).mode, undefined);
});
