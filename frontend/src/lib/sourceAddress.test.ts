import { describe, expect, it } from 'vitest';

import type { SourceAddressAxisResponse } from './api/generated/webtypes';
import {
	addressCount,
	checkNetwork,
	collapseNetworks,
	defaultNetwork,
	formatNetwork,
	lockStartsChecked,
	parseNetwork,
	pinStartsChecked,
	sourceCandidates,
	subnetFor,
	type SourceCandidate
} from './sourceAddress';

/** policy is an enabled axis at the server's default ceilings. */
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

describe('parseNetwork', () => {
	it.each([
		['10.1.1.0/24', '10.1.1.0/24'],
		['10.1.1.5/24', '10.1.1.0/24'],
		['10.1.1.5', '10.1.1.5/32'],
		['2001:db8::5/64', '2001:db8::/64'],
		['2001:db8::5', '2001:db8::5/128'],
		['::ffff:10.1.1.5/120', '10.1.1.0/24'],
		[' 10.1.1.0/24 ', '10.1.1.0/24']
	])('should read %s as %s', (input, want) => {
		const n = parseNetwork(input);
		expect(n && formatNetwork(n)).toBe(want);
	});

	it.each([
		'',
		'not-an-ip',
		'10.1.1.0/33',
		'10.1.1/24',
		'010.1.1.0/24',
		'2001:db8::/129',
		'1::2::3',
		'fe80::1%eth0'
	])('should refuse %j', (input) => {
		expect(parseNetwork(input)).toBeNull();
	});
});

describe('sourceCandidates', () => {
	it('should list reported addresses with their links and mark the observed one', () => {
		expect(sourceCandidates(['10.1.1.5/24', '203.0.113.9'], '203.0.113.9')).toEqual([
			{ address: '10.1.1.5', link: '10.1.1.5/24', observed: false, temporary: false, family: 4 },
			{ address: '203.0.113.9', link: undefined, observed: true, temporary: false, family: 4 }
		]);
	});

	it('should mark the addresses the host reported as temporary', () => {
		const got = sourceCandidates(['2001:db8::5/64'], '203.0.113.9', ['2001:db8::a1b2/64']);
		expect(got.map((c) => [c.address, c.temporary])).toEqual([
			['2001:db8::5', false],
			['2001:db8::a1b2', true],
			['203.0.113.9', false]
		]);
	});

	// A privacy host sends from its temporary address, so that is usually
	// the one the server saw: it is both.
	it('should mark an observed temporary address as both', () => {
		const got = sourceCandidates(['2001:db8::5/64'], '2001:db8::a1b2', ['2001:db8::a1b2/64']);
		expect(got.find((c) => c.address === '2001:db8::a1b2')).toEqual({
			address: '2001:db8::a1b2',
			link: '2001:db8::a1b2/64',
			observed: true,
			temporary: true,
			family: 6
		});
	});

	it('should add the observed address when the client did not report it', () => {
		expect(sourceCandidates(['10.1.1.5/24'], '203.0.113.9').map((c) => c.address)).toEqual([
			'10.1.1.5',
			'203.0.113.9'
		]);
	});

	it('should skip a reported value that is not an address', () => {
		expect(sourceCandidates(['weird', '10.1.1.5'], '').map((c) => c.address)).toEqual(['10.1.1.5']);
	});

	it('should render IPv6 compressed as the server does', () => {
		expect(sourceCandidates(['2001:0db8:0:0:0:0:0:5/64'], '')[0].address).toBe('2001:db8::5');
	});
});

describe('defaultNetwork', () => {
	it('should prefill the single host by default', () => {
		expect(
			defaultNetwork(
				{ address: '10.1.1.5', link: '10.1.1.5/24', observed: false, temporary: false, family: 4 },
				policy()
			)
		).toBe('10.1.1.5/32');
	});

	it('should prefill an IPv6 host by default', () => {
		expect(
			defaultNetwork(
				{
					address: '2001:db8::5',
					link: '2001:db8::5/64',
					observed: false,
					temporary: false,
					family: 6
				},
				policy()
			)
		).toBe('2001:db8::5/128');
	});

	it('should prefill the configured prefix around the address', () => {
		expect(
			defaultNetwork(
				{
					address: '2001:db8::5',
					link: '2001:db8::5/48',
					observed: false,
					temporary: false,
					family: 6
				},
				policy({ default_prefix_ipv6: 64 })
			)
		).toBe('2001:db8::/64');
	});

	it('should keep a reported link narrower than the configured prefix', () => {
		expect(
			defaultNetwork(
				{ address: '10.1.1.5', link: '10.1.1.5/28', observed: false, temporary: false, family: 4 },
				policy({ default_prefix_ipv4: 24 })
			)
		).toBe('10.1.1.0/28');
	});

	it('should apply the configured prefix to an address with no link', () => {
		expect(
			defaultNetwork(
				{ address: '203.0.113.9', observed: true, temporary: false, family: 4 },
				policy({ default_prefix_ipv4: 24 })
			)
		).toBe('203.0.113.0/24');
	});
});

describe('subnetFor', () => {
	it('should take the reported link when it is within the ceiling', () => {
		expect(
			subnetFor(
				{ address: '10.1.1.5', link: '10.1.1.5/24', observed: false, temporary: false, family: 4 },
				policy()
			)
		).toBe('10.1.1.0/24');
	});

	it('should narrow a reported link wider than the ceiling to the ceiling', () => {
		expect(
			subnetFor(
				{
					address: '172.16.8.20',
					link: '172.16.8.20/16',
					observed: false,
					temporary: false,
					family: 4
				},
				policy()
			)
		).toBe('172.16.8.0/24');
	});

	it('should take the single host when no link was reported', () => {
		expect(
			subnetFor({ address: '203.0.113.9', observed: true, temporary: false, family: 4 }, policy())
		).toBe('203.0.113.9/32');
	});

	it('should clamp an IPv6 link at the IPv6 ceiling', () => {
		expect(
			subnetFor(
				{
					address: '2001:db8::5',
					link: '2001:db8::5/48',
					observed: false,
					temporary: false,
					family: 6
				},
				policy()
			)
		).toBe('2001:db8::/64');
	});
});

describe('checkNetwork', () => {
	it.each([
		['should accept the host itself', '10.1.1.5/32', policy(), null],
		['should accept the host widened to the ceiling', '10.1.1.0/24', policy(), null],
		[
			'should refuse a network past the ceiling',
			'10.1.0.0/22',
			policy(),
			'Wider than the /24 this server allows.'
		],
		[
			'should refuse a network that does not contain the row',
			'10.2.0.0/24',
			policy(),
			'Does not contain 10.1.1.5.'
		],
		[
			'should refuse a value that is not a network',
			'ten',
			policy(),
			'Not a network. Write it as an address and prefix, such as 10.1.1.0/24.'
		],
		[
			'should accept a network inside an allowed network',
			'10.1.1.0/24',
			policy({ allowed_networks: ['10.0.0.0/8'] }),
			null
		],
		[
			'should refuse a network outside every allowed network',
			'10.1.1.0/24',
			policy({ allowed_networks: ['192.168.0.0/16'] }),
			'Outside the networks this server allows.'
		],
		[
			'should accept a wider network under a looser ceiling',
			'10.1.0.0/22',
			policy({ max_expansion_ipv4: 16 }),
			null
		]
	])('%s', (_name, value, axis, want) => {
		expect(checkNetwork(value, '10.1.1.5', axis)).toBe(want);
	});
});

describe('collapseNetworks', () => {
	it('should drop a network inside another and sort IPv4 first', () => {
		expect(
			collapseNetworks(['2001:db8::/64', '10.1.1.5/32', '10.1.1.0/24', '10.1.1.0/24'])
		).toEqual(['10.1.1.0/24', '2001:db8::/64']);
	});

	it('should keep unrelated networks apart', () => {
		expect(collapseNetworks(['172.16.8.0/24', '10.1.1.0/24'])).toEqual([
			'10.1.1.0/24',
			'172.16.8.0/24'
		]);
	});

	it('should yield nothing for an empty selection', () => {
		expect(collapseNetworks([])).toEqual([]);
	});
});

describe('addressCount', () => {
	it.each([
		['10.1.1.5/32', '1 address'],
		['10.1.0.0/22', '1,024 addresses'],
		['2001:db8::/64', '2^64 addresses'],
		['nope', null]
	])('should describe %s as %s', (value, want) => {
		expect(addressCount(value)).toBe(want);
	});
});

describe('starting selection', () => {
	const candidate = (overrides: Partial<SourceCandidate>): SourceCandidate => ({
		address: '2001:db8::5',
		link: '2001:db8::5/64',
		observed: false,
		temporary: false,
		family: 6,
		...overrides
	});

	it.each([
		{ name: 'a reported stable address', c: candidate({}), want: true },
		{
			name: 'a reported address the server also saw',
			c: candidate({ observed: true }),
			want: true
		},
		{
			name: 'an address only the server saw',
			c: candidate({ observed: true, link: undefined }),
			want: false
		},
		{
			name: 'a bare address an older client reported',
			c: candidate({ link: undefined }),
			want: true
		},
		{ name: 'a temporary address', c: candidate({ temporary: true }), want: false },
		{
			name: 'a temporary address the server saw',
			c: candidate({ temporary: true, observed: true }),
			want: false
		}
	])('should start the pin on $name: $want', ({ c, want }) => {
		expect(pinStartsChecked(c)).toBe(want);
	});

	// The lock is checked against the address the server sees, so it starts
	// there even when that address rotates; the table says it will.
	it.each([
		{ name: 'the observed address', c: candidate({ observed: true }), want: true },
		{
			name: 'an observed temporary address',
			c: candidate({ observed: true, temporary: true }),
			want: true
		},
		{ name: 'a reported address the server did not see', c: candidate({}), want: false }
	])('should start the lock on $name: $want', ({ c, want }) => {
		expect(lockStartsChecked(c)).toBe(want);
	});
});
