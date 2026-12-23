import { describe, it, expect } from 'vitest';
import { arrowHead, orthoPath } from './orthoPath';

/** IMM-3579: the rounded orthogonal path helper and the arrow head. */
describe('orthoPath (IMM-3579)', () => {
	it('draws a straight line as move and line', () => {
		expect(orthoPath([{ x: 0, y: 0 }, { x: 0, y: 20 }])).toBe('M0 0L0 20');
	});

	it('rounds an L-shaped corner with radius 6', () => {
		expect(orthoPath([{ x: 0, y: 0 }, { x: 0, y: 20 }, { x: 30, y: 20 }], 6)).toBe('M0 0L0 14Q0 20 6 20L30 20');
	});

	it('clamps the radius on a short segment (corner 4px from the previous one uses r 2)', () => {
		expect(orthoPath([{ x: 0, y: 0 }, { x: 0, y: 20 }, { x: 4, y: 20 }, { x: 4, y: 40 }])).toBe('M0 0L0 18Q0 20 2 20L2 20Q4 20 4 22L4 40');
	});

	it('removes duplicate and collinear points before drawing', () => {
		expect(orthoPath([{ x: 0, y: 0 }, { x: 0, y: 0 }, { x: 0, y: 10 }, { x: 0, y: 20 }, { x: 10, y: 20 }])).toBe('M0 0L0 15Q0 20 5 20L10 20');
	});

	it('returns an empty string under two points', () => {
		expect(orthoPath([])).toBe('');
		expect(orthoPath([{ x: 3, y: 3 }])).toBe('');
		expect(orthoPath([{ x: 3, y: 3 }, { x: 3, y: 3 }])).toBe('');
	});

	it('rounds numbers to one decimal with no trailing .0', () => {
		expect(orthoPath([{ x: 0.04, y: 0 }, { x: 0.04, y: 10.26 }])).toBe('M0 0L0 10.3');
	});
});

describe('arrowHead (IMM-3579)', () => {
	const tip = { x: 10, y: 10 };

	it('points down with its tip at the given point', () => {
		expect(arrowHead(tip, 'down')).toBe('M8 6L10 10L12 6Z');
	});

	it('points up', () => {
		expect(arrowHead(tip, 'up')).toBe('M8 14L10 10L12 14Z');
	});

	it('points left', () => {
		expect(arrowHead(tip, 'left')).toBe('M14 8L10 10L14 12Z');
	});

	it('points right', () => {
		expect(arrowHead(tip, 'right')).toBe('M6 8L10 10L6 12Z');
	});

	it('takes a size', () => {
		expect(arrowHead(tip, 'down', 6)).toBe('M7 4L10 10L13 4Z');
	});
});
