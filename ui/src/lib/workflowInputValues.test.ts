import { describe, expect, it } from 'vitest';
import { isChanged, rowControl, rowValueText, splitInputs, stepValue } from './workflowInputValues';

// IMM-3576: the run form's settings-rows rules.
const inp = (o: Record<string, unknown>) => ({ name: 'x', required: false, ...o }) as Parameters<typeof rowControl>[0];

describe('the run form rows', () => {
	it('makes a required input without a default a field and the rest rows', () => {
		const a = inp({ name: 'a', required: true });
		const b = inp({ name: 'b', required: true, default: 'z' });
		const c = inp({ name: 'c' });
		expect(splitInputs([c, a, b])).toEqual({ fields: [a], rows: [c, b] });
	});
	it('picks the control by type and option count', () => {
		expect(rowControl(inp({ type: 'choice', options: ['1', '2', '3', '4'] }))).toBe('segments');
		expect(rowControl(inp({ type: 'choice', options: ['1', '2', '3', '4', '5'] }))).toBe('select');
		expect(rowControl(inp({ type: 'number' }))).toBe('stepper');
		expect(rowControl(inp({ type: 'yes_no' }))).toBe('switch');
		expect(rowControl(inp({}))).toBe('text');
	});
	it('tells a changed value from the default', () => {
		expect(isChanged(inp({ default: 'a' }), 'a')).toBe(false);
		expect(isChanged(inp({ default: 'a' }), 'b')).toBe(true);
		expect(isChanged(inp({ type: 'yes_no' }), 'false')).toBe(false);
		expect(isChanged(inp({ type: 'yes_no' }), 'true')).toBe(true);
		expect(isChanged(inp({}), undefined)).toBe(false);
	});
	it('words a row value', () => {
		expect(rowValueText(inp({ type: 'yes_no' }), 'true')).toBe('yes');
		expect(rowValueText(inp({ type: 'yes_no' }), 'false')).toBe('no');
		expect(rowValueText(inp({}), '')).toBe('none');
		expect(rowValueText(inp({}), 'hi')).toBe('hi');
	});
	it('steps a number within its range', () => {
		const n = inp({ type: 'number', min: 1, max: 3 });
		expect(stepValue(n, '', 1)).toBe('1');
		expect(stepValue(n, '2', 1)).toBe('3');
		expect(stepValue(n, '3', 1)).toBe('3');
		expect(stepValue(n, '1', -1)).toBe('1');
		expect(stepValue(inp({ type: 'number' }), '', -1)).toBe('0');
	});
});
