import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { flushSync } from 'svelte';
import { describe, expect, it } from 'vitest';

import type { SourceAddressAxisResponse } from '#lib/api/generated/webtypes.js';
import type { SourceCandidate } from '#lib/sourceAddress.js';
import SourceAddressTable, { type SourceAddressColumn } from './SourceAddressTable.svelte';

/** policy is an enabled axis at the server's defaults. */
function policy(overrides: Partial<SourceAddressAxisResponse> = {}): SourceAddressAxisResponse {
	return {
		mode: 'optional',
		max_expansion_ipv4: 24,
		max_expansion_ipv6: 64,
		default_prefix_ipv4: 32,
		default_prefix_ipv6: 128,
		allowed_networks: [],
		max_entries: 8,
		...overrides
	};
}

const v6 = (host: string) => `2001:db8:4f2a:10:${host}`;

// Two addresses on one /24, two in one /64 (one of them the address the
// server saw), and an observed-only public address with no link.
const candidates: SourceCandidate[] = [
	{ address: '10.0.10.7', link: '10.0.10.7/24', observed: false, temporary: false, family: 4 },
	{ address: '10.0.10.2', link: '10.0.10.2/24', observed: false, temporary: false, family: 4 },
	{
		address: v6('1a2b:3c4d:5e6f:7081'),
		link: `${v6('1a2b:3c4d:5e6f:7081')}/64`,
		observed: false,
		temporary: false,
		family: 6
	},
	{
		address: v6('9e8d:7c6b:5a49:3827'),
		link: `${v6('9e8d:7c6b:5a49:3827')}/64`,
		observed: true,
		temporary: false,
		family: 6
	},
	{ address: '203.0.113.9', observed: true, temporary: false, family: 4 }
];

function pinColumn(overrides: Partial<SourceAddressColumn> = {}): SourceAddressColumn {
	return {
		label: 'Pin',
		title: 'Certificate pin',
		description: 'Written into every certificate.',
		emptyText: 'none, certificates work from any address',
		policy: policy(),
		startsChecked: (c) => c.link !== undefined,
		...overrides
	};
}

function lockColumn(overrides: Partial<SourceAddressColumn> = {}): SourceAddressColumn {
	return {
		label: 'Lock',
		title: 'Retrieval lock',
		description: 'Where this code may be redeemed from.',
		emptyText: 'none, the code can be redeemed from anywhere',
		policy: policy(),
		startsChecked: (c) => c.observed,
		...overrides
	};
}

interface Bound {
	pinNetworks: string[];
	retrievalNetworks: string[];
	pinProblem: string | null;
	retrievalProblem: string | null;
}

/** mount renders the table and returns a reader for what it binds out. */
function mount(
	options: {
		pin?: SourceAddressColumn | null;
		retrieval?: SourceAddressColumn | null;
		candidates?: SourceCandidate[];
	} = {}
): Bound {
	const bound: Bound = {
		pinNetworks: [],
		retrievalNetworks: [],
		pinProblem: null,
		retrievalProblem: null
	};
	render(SourceAddressTable, {
		pin: options.pin === null ? undefined : (options.pin ?? pinColumn()),
		retrieval: options.retrieval === null ? undefined : (options.retrieval ?? lockColumn()),
		candidates: options.candidates ?? candidates,
		get pinNetworks() {
			return bound.pinNetworks;
		},
		set pinNetworks(v: string[]) {
			bound.pinNetworks = v;
		},
		get retrievalNetworks() {
			return bound.retrievalNetworks;
		},
		set retrievalNetworks(v: string[]) {
			bound.retrievalNetworks = v;
		},
		get pinProblem() {
			return bound.pinProblem;
		},
		set pinProblem(v: string | null) {
			bound.pinProblem = v;
		},
		get retrievalProblem() {
			return bound.retrievalProblem;
		},
		set retrievalProblem(v: string | null) {
			bound.retrievalProblem = v;
		}
	});
	flushSync();
	return bound;
}

/** wholePin switches the pin column of a row to its subnet, optionally typing one. */
async function wholePin(group: number, value?: string) {
	await userEvent.click(screen.getByTestId(`source-pin-whole-${group}`));
	if (value !== undefined) {
		const field = screen.getByTestId(`source-pin-value-${group}`);
		await userEvent.clear(field);
		await userEvent.type(field, value);
	}
}

describe('SourceAddressTable', () => {
	describe('layout', () => {
		it('should head each reported subnet', () => {
			mount();
			expect(screen.getByTestId('source-subnet-0')).toHaveTextContent('10.0.10.0/24');
			expect(screen.getByTestId('source-subnet-1')).toHaveTextContent('2001:db8:4f2a:10::/64');
		});

		it('should list an unreported observed address without a subnet heading', () => {
			mount();
			expect(screen.queryByTestId('source-subnet-2')).not.toBeInTheDocument();
			expect(screen.getByTestId('source-address-2-0')).toHaveTextContent('203.0.113.9');
		});

		it('should offer a column per enabled axis', () => {
			mount();
			expect(screen.getByTestId('source-pin')).toHaveTextContent('Pin');
			expect(screen.getByTestId('source-retrieval')).toHaveTextContent('Lock');
		});

		it('should leave out the column of a disabled axis', () => {
			mount({ retrieval: null });
			expect(screen.queryByTestId('source-retrieval')).not.toBeInTheDocument();
			expect(screen.queryByTestId('source-retrieval-check-0-0')).not.toBeInTheDocument();
		});

		it('should explain each column once', () => {
			mount();
			expect(screen.getByText('Written into every certificate.')).toBeInTheDocument();
			expect(screen.getByText('Where this code may be redeemed from.')).toBeInTheDocument();
		});

		it('should mark the address the server saw', () => {
			mount();
			expect(screen.queryByTestId('source-seen-1-0')).not.toBeInTheDocument();
			expect(screen.getByTestId('source-seen-1-1')).toHaveTextContent('seen by this server');
		});

		it('should dim the part of an address its subnet shares', () => {
			mount();
			expect(screen.getByTestId('source-prefix-1-0')).toHaveTextContent('2001:db8:4f2a:10:');
		});

		it('should let an IPv6 address wrap only after a colon', () => {
			mount();
			const address = screen.getByTestId('source-address-1-0');
			expect(address.querySelectorAll('wbr')).toHaveLength(7);
		});

		it('should not repeat that the client reported an address', () => {
			mount();
			expect(screen.queryByText(/reported by the client/)).not.toBeInTheDocument();
		});
	});

	describe('long subnets', () => {
		const many: SourceCandidate[] = ['1', '2', '3', '4', '5', '6'].map((n, i) => ({
			address: v6(`1:2:3:${n}`),
			link: `${v6(`1:2:3:${n}`)}/64`,
			observed: i === 5,
			temporary: false,
			family: 6
		}));

		it('should show the first addresses and the observed one', () => {
			mount({ candidates: many });
			expect(screen.getByTestId('source-address-0-2')).toBeInTheDocument();
			expect(screen.queryByTestId('source-address-0-3')).not.toBeInTheDocument();
			expect(screen.getByTestId('source-address-0-5')).toBeInTheDocument();
		});

		it('should say how many more there are', () => {
			mount({ candidates: many });
			expect(screen.getByTestId('source-more-0')).toHaveTextContent('Show 2 more');
		});

		it('should show the rest on request', async () => {
			mount({ candidates: many });
			await userEvent.click(screen.getByTestId('source-more-0'));
			expect(screen.getByTestId('source-address-0-3')).toBeInTheDocument();
		});

		it('should still send the hidden addresses', () => {
			const bound = mount({ candidates: many });
			expect(bound.pinNetworks).toHaveLength(6);
		});
	});

	describe('hosts', () => {
		it('should bind each checked address as its own host network', () => {
			const bound = mount();
			expect(bound.pinNetworks).toEqual([
				'10.0.10.2/32',
				'10.0.10.7/32',
				`${v6('1a2b:3c4d:5e6f:7081')}/128`,
				`${v6('9e8d:7c6b:5a49:3827')}/128`
			]);
		});

		it('should start the lock on the addresses the server saw', () => {
			const bound = mount();
			expect(bound.retrievalNetworks).toEqual([
				'203.0.113.9/32',
				`${v6('9e8d:7c6b:5a49:3827')}/128`
			]);
		});

		it('should change only the column that was clicked', async () => {
			const bound = mount();
			await userEvent.click(screen.getByTestId('source-pin-check-1-1'));
			expect(bound.pinNetworks).not.toContain(`${v6('9e8d:7c6b:5a49:3827')}/128`);
			expect(bound.retrievalNetworks).toContain(`${v6('9e8d:7c6b:5a49:3827')}/128`);
		});

		it('should name the address and column on each checkbox', () => {
			mount();
			expect(screen.getByRole('checkbox', { name: 'Pin 10.0.10.7' })).toBeChecked();
			expect(screen.getByRole('checkbox', { name: 'Lock 10.0.10.7' })).not.toBeChecked();
		});

		it("should prefill each column's default prefix", () => {
			const bound = mount({
				pin: pinColumn({ policy: policy({ default_prefix_ipv4: 28, default_prefix_ipv6: 64 }) })
			});
			expect(bound.pinNetworks).toEqual(['10.0.10.0/28', '2001:db8:4f2a:10::/64']);
		});

		it('should explain a host outside the allowed networks', () => {
			mount({ pin: pinColumn({ policy: policy({ allowed_networks: ['2001:db8::/32'] }) }) });
			expect(screen.getByTestId('source-pin-note-0-0')).toHaveTextContent(
				'Pin: Outside the networks this server allows.'
			);
		});
	});

	describe('whole subnet', () => {
		// #325: with the ceiling at a single host, the row's subnet is just its
		// first address, so offering it would send one host as a "subnet".
		it.each([
			{ family: 'IPv6', group: 1, ceiling: { max_expansion_ipv6: 128 } },
			{ family: 'IPv4', group: 0, ceiling: { max_expansion_ipv4: 32 } }
		])('should not offer the whole subnet at an $family host ceiling', ({ group, ceiling }) => {
			mount({
				pin: pinColumn({ policy: policy(ceiling) }),
				retrieval: lockColumn({ policy: policy(ceiling) })
			});
			expect(screen.queryByTestId(`source-pin-whole-${group}`)).not.toBeInTheDocument();
			expect(screen.queryByTestId(`source-retrieval-whole-${group}`)).not.toBeInTheDocument();
		});

		it('should offer the whole subnet when the ceiling is wider than a host', () => {
			mount({ pin: pinColumn({ policy: policy({ max_expansion_ipv6: 120 }) }) });
			expect(screen.getByTestId('source-pin-whole-1')).toBeInTheDocument();
		});

		it('should send the subnet instead of its hosts', async () => {
			const bound = mount();
			await wholePin(1);
			expect(bound.pinNetworks).toEqual(['10.0.10.2/32', '10.0.10.7/32', '2001:db8:4f2a:10::/64']);
		});

		it('should leave the other column alone', async () => {
			const bound = mount();
			await wholePin(1);
			expect(bound.retrievalNetworks).toContain(`${v6('9e8d:7c6b:5a49:3827')}/128`);
		});

		it('should offer no subnet for a lone unreported address', () => {
			mount();
			expect(screen.queryByTestId('source-pin-whole-2')).not.toBeInTheDocument();
		});

		it('should prefill the subnet clamped to the ceiling', async () => {
			mount({
				candidates: [
					{
						address: '172.16.8.20',
						link: '172.16.8.20/16',
						observed: false,
						temporary: false,
						family: 4
					},
					{
						address: '172.16.8.21',
						link: '172.16.8.21/16',
						observed: false,
						temporary: false,
						family: 4
					}
				]
			});
			await wholePin(0);
			expect(screen.getByTestId('source-pin-value-0')).toHaveValue('172.16.8.0/24');
		});

		it('should say how many addresses the subnet covers', async () => {
			mount();
			await wholePin(0);
			expect(screen.getByTestId('source-pin-note-0')).toHaveTextContent(
				'256 addresses, covers all 2'
			);
		});

		it('should explain a subnet wider than the ceiling', async () => {
			mount();
			await wholePin(0, '10.0.8.0/22');
			expect(screen.getByTestId('source-pin-note-0')).toHaveTextContent('Wider than the /24');
		});

		it('should mark the addresses a narrowed subnet leaves out', async () => {
			mount();
			await wholePin(0, '10.0.10.4/30');
			expect(screen.getByTestId('source-pin-note-0')).toHaveTextContent('covers 1 of 2');
			expect(screen.getByTestId('source-pin-uncovered-0-1')).toHaveTextContent('not covered');
		});

		it('should refuse a subnet that covers none of the row', async () => {
			const bound = mount();
			await wholePin(0, '10.0.11.0/24');
			expect(screen.getByTestId('source-pin-note-0')).toHaveTextContent(
				"Contains none of this group's addresses."
			);
			expect(bound.pinProblem).toBe('Fix the certificate pin network marked above.');
		});

		it('should go back to the hosts when the switch is turned off', async () => {
			const bound = mount();
			await wholePin(0);
			await userEvent.click(screen.getByTestId('source-pin-whole-0'));
			expect(bound.pinNetworks).toContain('10.0.10.7/32');
		});
	});

	// A privacy host holds one stable address per link and a rotating one it
	// sends from; the second is what the server saw.
	describe('rotating addresses', () => {
		const rotating: SourceCandidate[] = [
			{
				address: '10.0.10.7',
				link: '10.0.10.7/24',
				observed: false,
				temporary: false,
				family: 4
			},
			{
				address: v6('1c2d:3e4f:5a6b:7c8d'),
				link: `${v6('1c2d:3e4f:5a6b:7c8d')}/64`,
				observed: false,
				temporary: false,
				family: 6
			},
			{
				address: v6('a1b2:c3d4:e5f6:789a'),
				link: `${v6('a1b2:c3d4:e5f6:789a')}/64`,
				observed: true,
				temporary: true,
				family: 6
			}
		];

		it('should mark a temporary address as rotating', () => {
			mount({ candidates: rotating });
			expect(screen.getByTestId('source-rotating-1-1')).toHaveTextContent('rotating');
			expect(screen.queryByTestId('source-rotating-1-0')).not.toBeInTheDocument();
		});

		it('should warn on a link that holds one, and point to the whole subnet', () => {
			mount({ candidates: rotating });
			expect(screen.getByTestId('source-rotating-note-1')).toHaveTextContent(
				/change within a day.*whole subnet/
			);
			expect(screen.queryByTestId('source-rotating-note-0')).not.toBeInTheDocument();
		});

		// With max_expansion at the host, there is no subnet to point to.
		it('should not point to the whole subnet when no column can widen', () => {
			const host = policy({ max_expansion_ipv6: 128 });
			mount({
				candidates: rotating,
				pin: pinColumn({ policy: host }),
				retrieval: lockColumn({ policy: host })
			});
			const note = screen.getByTestId('source-rotating-note-1');
			expect(note).toHaveTextContent('change within a day');
			expect(note).not.toHaveTextContent('whole subnet');
		});
	});

	describe('summary', () => {
		it('should count the networks each column sends', () => {
			mount();
			expect(screen.getByTestId('source-pin-result')).toHaveTextContent('Pin: 4 networks');
			expect(screen.getByTestId('source-retrieval-result')).toHaveTextContent('Lock: 2 networks');
		});

		it('should list the networks it counts', () => {
			mount();
			expect(screen.getByTestId('source-retrieval-result')).toHaveTextContent('203.0.113.9/32');
		});

		it('should say what no selection means', () => {
			mount({ pin: pinColumn({ startsChecked: () => false }) });
			expect(screen.getByTestId('source-pin-result')).toHaveTextContent(
				'Pin: none, certificates work from any address'
			);
		});

		it('should hold approval when required and nothing is checked', () => {
			const bound = mount({
				pin: pinColumn({ policy: policy({ mode: 'required' }), startsChecked: () => false })
			});
			expect(bound.pinProblem).toBe('Choose at least one network for the certificate pin.');
		});

		it('should hold approval past max_entries', () => {
			const bound = mount({ pin: pinColumn({ policy: policy({ max_entries: 3 }) }) });
			expect(bound.pinProblem).toBe('The certificate pin allows at most 3 networks.');
			expect(screen.getByTestId('source-pin-result')).toHaveTextContent('at most 3');
		});

		it('should report no problem for a valid selection', () => {
			const bound = mount();
			expect(bound.pinProblem).toBeNull();
			expect(bound.retrievalProblem).toBeNull();
		});
	});
});
