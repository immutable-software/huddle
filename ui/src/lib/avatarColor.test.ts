import { describe, expect, it } from 'vitest';
import { AVATAR_SLOTS, avatarInitial, avatarSlot } from './avatarColor';

describe('avatarSlot (IMM-3359)', () => {
	it('gives one subject the same colour every time', () => {
		expect(avatarSlot('700000000000000000001')).toBe(avatarSlot('700000000000000000001'));
	});

	it('stays within the token slots', () => {
		for (let i = 0; i < 200; i++) {
			const s = avatarSlot(`subject-${i}`);
			expect(s).toBeGreaterThanOrEqual(1);
			expect(s).toBeLessThanOrEqual(AVATAR_SLOTS);
		}
	});

	it('spreads different people over the slots', () => {
		const seen = new Set(Array.from({ length: 60 }, (_, i) => avatarSlot(`70000000000000000${i}`)));
		expect(seen.size).toBe(AVATAR_SLOTS);
	});
});

describe('avatarInitial', () => {
	it('is the upper-cased first letter or digit', () => {
		expect(avatarInitial('ada Example')).toBe('A');
		expect(avatarInitial('  éric')).toBe('É');
		expect(avatarInitial('token:acme')).toBe('T');
	});

	it('is a question mark when there is nothing to show', () => {
		expect(avatarInitial('')).toBe('?');
		expect(avatarInitial(' -- ')).toBe('?');
	});
});
