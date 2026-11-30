import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { flushSync } from 'svelte';
import { describe, expect, it } from 'vitest';

import type { SourceAddressAxisResponse } from '#lib/api/generated/webtypes.js';
import type { SourceCandidate } from '#lib/sourceAddress.js';
import SourceAddressPicker from './SourceAddressPicker.svelte';

/** policy is an enabled axis at the server's default ceilings. */
function policy(overrides: Partial<SourceAddressAxisResponse> = {}): SourceAddressAxisResponse {
	return {
		mode: 'optional',
		max_expansion_ipv4: 24,
		max_expansion_ipv6: 64,
		allowed_networks: [],
		max_entries: 8,
		...overrides
	};
}

const candidates: SourceCandidate[] = [
	{ address: '10.1.1.5', link: '10.1.1.5/24', observed: false, family: 4 },
	{ address: '172.16.8.20', link: '172.16.8.20/16', observed: false, family: 4 },
	{ address: '203.0.113.9', observed: true, family: 4 }
];

/** mount renders the picker and returns a reader for what it binds out. */
function mount(
	overrides: Partial<{
		policy: SourceAddressAxisResponse;
		startsChecked: (c: SourceCandidate) => boolean;
	}> = {}
) {
	const bound = { networks: [] as string[], problem: null as string | null };
	render(SourceAddressPicker, {
		axis: 'pin',
		title: 'Certificate pin',
		description: 'Written into every certificate.',
		emptyText: 'No pin: certificates work from any address.',
		policy: overrides.policy ?? policy(),
		candidates,
		startsChecked: overrides.startsChecked ?? ((c: SourceCandidate) => !c.observed),
		get networks() {
			return bound.networks;
		},
		set networks(v: string[]) {
			bound.networks = v;
		},
		get problem() {
			return bound.problem;
		},
		set problem(v: string | null) {
			bound.problem = v;
		}
	});
	flushSync();
	return bound;
}

describe('SourceAddressPicker', () => {
	it('should offer every candidate with its provenance', () => {
		mount();
		expect(screen.getAllByText('reported by the client')).toHaveLength(2);
	});

	it('should mark the address the server saw', () => {
		mount();
		expect(screen.getByText('seen by this server')).toBeInTheDocument();
	});

	it('should prefill a reported link clamped to the ceiling', () => {
		mount();
		expect(screen.getByTestId('source-pin-value-1')).toHaveValue('172.16.8.0/24');
	});

	it('should bind the checked rows as collapsed networks', () => {
		const bound = mount();
		expect(bound.networks).toEqual(['10.1.1.0/24', '172.16.8.0/24']);
	});

	it('should let the approver mix in the observed address', async () => {
		const bound = mount();
		await userEvent.click(screen.getByTestId('source-pin-check-2'));
		expect(bound.networks).toEqual(['10.1.1.0/24', '172.16.8.0/24', '203.0.113.9/32']);
	});

	it('should explain a network wider than the ceiling', async () => {
		mount();
		const field = screen.getByTestId('source-pin-value-0');
		await userEvent.clear(field);
		await userEvent.type(field, '10.1.0.0/22');
		expect(screen.getByTestId('source-pin-note-0')).toHaveTextContent('Wider than the /24');
	});

	it('should hold approval while a network is invalid', async () => {
		const bound = mount();
		const field = screen.getByTestId('source-pin-value-0');
		await userEvent.clear(field);
		await userEvent.type(field, '10.2.0.0/24');
		expect(bound.problem).toBe('Fix the certificate pin network marked above.');
	});

	it('should accept a network the approver widened within the ceiling', async () => {
		const bound = mount({ policy: policy({ max_expansion_ipv4: 16 }) });
		const field = screen.getByTestId('source-pin-value-0');
		await userEvent.clear(field);
		await userEvent.type(field, '10.1.0.0/22');
		expect(bound.networks).toContain('10.1.0.0/22');
	});

	it('should say what no selection means when nothing is checked', () => {
		mount({ startsChecked: () => false });
		expect(screen.getByTestId('source-pin-result')).toHaveTextContent(
			'No pin: certificates work from any address.'
		);
	});

	it('should hold approval when required and nothing is checked', () => {
		const bound = mount({ policy: policy({ mode: 'required' }), startsChecked: () => false });
		expect(bound.problem).toBe('Choose at least one network for the certificate pin.');
	});

	it('should hold approval past max_entries', () => {
		const bound = mount({ policy: policy({ max_entries: 1 }) });
		expect(bound.problem).toBe('The certificate pin allows at most 1 networks.');
	});

	it('should report no problem for a valid optional selection', () => {
		const bound = mount();
		expect(bound.problem).toBeNull();
	});
});
