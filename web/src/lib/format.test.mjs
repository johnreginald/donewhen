import { test } from 'node:test';
import assert from 'node:assert/strict';
import { tokens } from './format.js';

// The sessions views show token counts compactly: 950, 9.5k, 218.3k, 10.9B.
test('tokens', () => {
	// Under a thousand the number is exact: nothing is gained by rounding it.
	assert.equal(tokens(0), '0');
	assert.equal(tokens(950), '950');
	assert.equal(tokens(999), '999');

	// One decimal, dropped when it is .0.
	assert.equal(tokens(1000), '1k');
	assert.equal(tokens(9500), '9.5k');
	assert.equal(tokens(27_400), '27.4k');
	assert.equal(tokens(218_276), '218.3k');
	assert.equal(tokens(100_000_000), '100M');
	assert.equal(tokens(10_862_878_067), '10.9B');
	assert.equal(tokens(1_000_000_000_000), '1T');

	// The unit is the largest with a whole part: 719M is not "0.7B".
	assert.equal(tokens(719_073_489), '719.1M');
	assert.equal(tokens(999_999_999), '1B');

	// Rounding happens before the unit is chosen, so the boundary carries up
	// instead of printing 1000 of a smaller unit.
	assert.equal(tokens(999_999), '1M');
	assert.equal(tokens(999_999_999_999), '1T');

	// Negative and non-numeric input fall back to something printable.
	assert.equal(tokens(undefined), '0');
	assert.equal(tokens(null), '0');
	assert.equal(tokens('1200'), '1.2k');
});
