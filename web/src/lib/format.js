// Small display formatters shared across views.

// rel renders a timestamp as "5m ago", falling back to a date after a week.
export function rel(iso) {
	if (!iso) return '';
	const s = Math.floor((Date.now() - new Date(iso).getTime()) / 1000);
	if (s < 60) return 'just now';
	if (s < 3600) return Math.floor(s / 60) + 'm ago';
	if (s < 86400) return Math.floor(s / 3600) + 'h ago';
	if (s < 604800) return Math.floor(s / 86400) + 'd ago';
	return new Date(iso).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
}

// Units from largest to smallest. A count is written in the largest unit that
// has a whole part, so 719,073,489 is "719.1M" and not "0.7B".
const TOKEN_UNITS = [
	[1e12, 'T'],
	[1e9, 'B'],
	[1e6, 'M'],
	[1e3, 'k']
];

// tokens renders a token count compactly: 950, 9.5k, 218.3k, 719.1M, 10.9B.
// One decimal, dropped when it is .0, so 100,000,000 is "100M". The rounding
// happens before the unit is chosen: 999,999 rounds up to "1M", not "1000k".
export function tokens(n) {
	const v = Number(n) || 0;
	if (v < 1000) return String(v);
	let i = TOKEN_UNITS.findIndex(([div]) => v >= div);
	let [div, unit] = TOKEN_UNITS[i];
	let s = (v / div).toFixed(1);
	if (Number(s) >= 1000 && i > 0) {
		// The rounding carried into the next unit up.
		[div, unit] = TOKEN_UNITS[i - 1];
		s = (v / div).toFixed(1);
	}
	return s.replace(/\.0$/, '') + unit;
}

// duration renders the time between two timestamps: 42s, 3m 5s, 1h 2m.
export function duration(fromIso, toIso) {
	if (!fromIso) return '';
	const end = toIso ? new Date(toIso).getTime() : Date.now();
	const s = Math.max(0, Math.round((end - new Date(fromIso).getTime()) / 1000));
	if (s < 60) return s + 's';
	if (s < 3600) return Math.floor(s / 60) + 'm ' + (s % 60) + 's';
	return Math.floor(s / 3600) + 'h ' + Math.floor((s % 3600) / 60) + 'm';
}

// usd renders a dollar amount with cents, or more precision below a cent.
export function usd(n) {
	if (!n) return '$0.00';
	return n < 0.01 ? '$' + n.toFixed(4) : '$' + n.toFixed(2);
}

// One-line description of a history event, shared by the Activity timeline and the issue peek.
export function activityVerb(a) {
	switch (a.kind) {
		case 'created':
			return `created${a.to ? ' in ' + a.to : ''}`;
		case 'state_changed':
			return `${a.from} → ${a.to}`;
		case 'priority_changed':
			return `priority ${a.from} → ${a.to}`;
		case 'epic_changed':
			return `epic ${a.from} → ${a.to}`;
		case 'title_changed':
			return 'renamed the issue';
		case 'labels_changed':
			return `labels ${a.from || 'none'} → ${a.to || 'none'}`;
		case 'assignee_changed':
			return `assignee ${a.from || 'none'} → ${a.to || 'none'}`;
		case 'description_changed':
			return 'edited the description';
		case 'commit_linked':
			return `linked commit ${(a.to || '').slice(0, 7)}${a.detail ? ' ' + a.detail : ''}`;
		case 'criterion_checked':
			return `${a.to === 'true' ? 'ticked' : 'unticked'} “${a.from}”`;
		case 'artifact_written':
			return `wrote artifact “${a.detail}”`;
		case 'epic_archived':
			return a.detail ? `archived epic “${a.detail}”` : 'archived an epic';
		case 'epic_unarchived':
			return a.detail ? `unarchived epic “${a.detail}”` : 'unarchived an epic';
		case 'gate_overridden':
			return `forced past the done-when gate to ${a.to}`;
		case 'deleted':
			return 'deleted';
		default: {
			const k = a.kind.replace(/_/g, ' ');
			return a.detail ? `${k}: ${a.detail}` : k;
		}
	}
}
