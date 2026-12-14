/**
 * IMM-3359: the avatar of a person's message in the session stream. Each person gets one of AVATAR_SLOTS colours
 * (the `--avatar-N-bg` / `--avatar-N-fg` theme tokens), chosen from their subject so it never changes between
 * renders, sessions or devices.
 */
export const AVATAR_SLOTS = 6;

/** The slot (1..AVATAR_SLOTS) of a subject: FNV-1a over the string, so the same subject always gets the same colour. */
export function avatarSlot(subject: string): number {
	let h = 0x811c9dc5;
	for (let i = 0; i < subject.length; i++) {
		h ^= subject.charCodeAt(i);
		h = Math.imul(h, 0x01000193) >>> 0;
	}
	return (h % AVATAR_SLOTS) + 1;
}

/** The letter an avatar shows: the first letter or digit of the name, upper-cased; "?" when it has none. */
export function avatarInitial(name: string): string {
	const m = /[\p{L}\p{N}]/u.exec(name.trim());
	return m ? m[0].toUpperCase() : '?';
}
