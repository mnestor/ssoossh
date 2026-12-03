// Address arithmetic for the source-address pickers on a service approval.
//
// The server is the authority: it re-checks every network on approve
// (sourceAddressAxisPolicy.resolveSelection in server/service). This module
// mirrors those rules so the page can explain a refusal before the click,
// and nothing here widens or decides anything on its own.

import type { SourceAddressAxisResponse } from '#lib/api/generated/webtypes.js';

/** A parsed address: its family and its value as an unsigned integer. */
interface ParsedAddress {
	family: 4 | 6;
	value: bigint;
}

/** A parsed network, masked: no host bits set. */
export interface ParsedNetwork {
	family: 4 | 6;
	value: bigint;
	bits: number;
}

/** One address the request carried, offered as a row in each picker. */
export interface SourceCandidate {
	/** The address alone, canonical as the server sent it. */
	address: string;
	/** The network the host reported it on ("10.1.1.5/24"), if any. */
	link?: string;
	/** True for the address ssoosshd saw the request come from. */
	observed: boolean;
	/** True for an IPv6 privacy address the host reported; it rotates within a day. */
	temporary: boolean;
	family: 4 | 6;
}

/**
 * One row group of the source-address table: the addresses the request
 * carried on one reported link, or a lone address with no link.
 */
export interface SourceRow {
	/** The reported link, masked, or the single host when none was reported. */
	key: string;
	/** True for one address the client reported no link for. */
	lone: boolean;
	members: SourceCandidate[];
}

/**
 * One axis's settings for one row group, as the approver has set them.
 * Each checked address is sent as its own network, unless the row is
 * switched to its whole subnet, which is then sent instead.
 */
export interface AxisRow {
	/** Whether this axis sends the row's subnet instead of its checked hosts. */
	whole: boolean;
	/** The subnet this axis offers for the row, as accepted or typed. */
	value: string;
	/** Per member: whether its own network is sent. */
	checked: boolean[];
	/** Per member: its own network, the host unless default_prefix widens it. */
	values: string[];
}

/** familyBits is an address family's width. */
function familyBits(family: 4 | 6): number {
	return family === 4 ? 32 : 128;
}

/** parseIPv4 reads a dotted quad, or null. */
function parseIPv4(text: string): bigint | null {
	const parts = text.split('.');
	if (parts.length !== 4) {
		return null;
	}
	let value = 0n;
	for (const part of parts) {
		if (!/^\d{1,3}$/.test(part) || (part.length > 1 && part.startsWith('0'))) {
			return null;
		}
		const n = Number(part);
		if (n > 255) {
			return null;
		}
		value = (value << 8n) | BigInt(n);
	}
	return value;
}

/** parseIPv6 reads an IPv6 address, with :: and a trailing dotted quad, or null. */
function parseIPv6(text: string): bigint | null {
	if (text.includes('%')) {
		return null;
	}
	let groups: string[];
	const halves = text.split('::');
	if (halves.length > 2) {
		return null;
	}
	const head = halves[0] ? halves[0].split(':') : [];
	const tail = halves.length === 2 && halves[1] ? halves[1].split(':') : [];
	// A trailing dotted quad counts as two groups.
	const expand = (list: string[]): string[] | null => {
		const last = list[list.length - 1];
		if (last && last.includes('.')) {
			const v4 = parseIPv4(last);
			if (v4 === null) {
				return null;
			}
			return [...list.slice(0, -1), (v4 >> 16n).toString(16), (v4 & 0xffffn).toString(16)];
		}
		return list;
	};
	const h = halves.length === 2 ? head : expand(head);
	const t = halves.length === 2 ? expand(tail) : [];
	if (h === null || t === null) {
		return null;
	}
	if (halves.length === 2) {
		const missing = 8 - h.length - t.length;
		if (missing < 1) {
			return null;
		}
		groups = [...h, ...Array<string>(missing).fill('0'), ...t];
	} else {
		groups = h;
	}
	if (groups.length !== 8) {
		return null;
	}
	let value = 0n;
	for (const group of groups) {
		if (!/^[0-9a-fA-F]{1,4}$/.test(group)) {
			return null;
		}
		value = (value << 16n) | BigInt(parseInt(group, 16));
	}
	return value;
}

/** parseAddress reads an IPv4 or IPv6 address, unmapping IPv4-mapped IPv6. */
function parseAddress(text: string): ParsedAddress | null {
	const v4 = parseIPv4(text);
	if (v4 !== null) {
		return { family: 4, value: v4 };
	}
	const v6 = parseIPv6(text);
	if (v6 === null) {
		return null;
	}
	if (v6 >> 32n === 0xffffn) {
		return { family: 4, value: v6 & 0xffffffffn };
	}
	return { family: 6, value: v6 };
}

/** mask returns value with every bit past the prefix cleared. */
function mask(value: bigint, bits: number, family: 4 | 6): bigint {
	const width = familyBits(family);
	const hostBits = BigInt(width - bits);
	return (value >> hostBits) << hostBits;
}

/**
 * parseNetwork reads "address/bits" or a bare address (a single host),
 * masked, or null when it is neither.
 */
export function parseNetwork(text: string): ParsedNetwork | null {
	const trimmed = text.trim();
	const slash = trimmed.indexOf('/');
	const addrText = slash < 0 ? trimmed : trimmed.slice(0, slash);
	const address = parseAddress(addrText);
	if (!address) {
		return null;
	}
	let bits = familyBits(address.family);
	if (slash >= 0) {
		const bitsText = trimmed.slice(slash + 1);
		if (!/^\d{1,3}$/.test(bitsText)) {
			return null;
		}
		bits = Number(bitsText);
		// An IPv4-mapped prefix keeps the mapping's 96 bits on the server.
		if (address.family === 4 && parseIPv4(addrText) === null) {
			bits -= 96;
		}
		if (bits < 0 || bits > familyBits(address.family)) {
			return null;
		}
	}
	return { family: address.family, value: mask(address.value, bits, address.family), bits };
}

/** formatAddress renders an address value in its family's usual form. */
function formatAddress(value: bigint, family: 4 | 6): string {
	if (family === 4) {
		return [24n, 16n, 8n, 0n].map((shift) => String((value >> shift) & 0xffn)).join('.');
	}
	const groups: number[] = [];
	for (let shift = 112n; shift >= 0n; shift -= 16n) {
		groups.push(Number((value >> shift) & 0xffffn));
	}
	// Compress the longest run of two or more zero groups, as Go does.
	let bestStart = -1;
	let bestLength = 0;
	for (let i = 0; i < 8;) {
		if (groups[i] !== 0) {
			i++;
			continue;
		}
		let j = i;
		while (j < 8 && groups[j] === 0) {
			j++;
		}
		if (j - i > bestLength && j - i >= 2) {
			bestStart = i;
			bestLength = j - i;
		}
		i = j;
	}
	const hex = groups.map((g) => g.toString(16));
	if (bestStart < 0) {
		return hex.join(':');
	}
	const left = hex.slice(0, bestStart).join(':');
	const right = hex.slice(bestStart + bestLength).join(':');
	return `${left}::${right}`;
}

/** formatNetwork renders a parsed network as the server stores it. */
export function formatNetwork(network: ParsedNetwork): string {
	return `${formatAddress(network.value, network.family)}/${network.bits}`;
}

/** contains reports whether network holds address. */
function contains(network: ParsedNetwork, address: ParsedAddress): boolean {
	return (
		network.family === address.family &&
		mask(address.value, network.bits, network.family) === network.value
	);
}

/** within reports whether inner sits inside (or equals) outer. */
function within(inner: ParsedNetwork, outer: ParsedNetwork): boolean {
	return (
		inner.family === outer.family &&
		outer.bits <= inner.bits &&
		mask(inner.value, outer.bits, outer.family) === outer.value
	);
}

/**
 * sourceCandidates lists the addresses a request carried: every parseable
 * entry the client reported (with its link when it sent one), stable ones
 * first, then its temporary ones, and the address the server observed, once
 * each. The observed and the temporary ones are marked, so a row can say
 * which it is.
 */
export function sourceCandidates(
	reported: string[],
	observedIP: string,
	temporary: string[] = []
): SourceCandidate[] {
	const out: SourceCandidate[] = [];
	const observed = parseAddress(observedIP);
	const add = (address: ParsedAddress, link?: ParsedNetwork, rotating = false) => {
		const text = formatAddress(address.value, address.family);
		const existing = out.find((c) => c.address === text);
		if (existing) {
			existing.link ??= link ? `${text}/${link.bits}` : undefined;
			return;
		}
		out.push({
			address: text,
			link: link ? `${text}/${link.bits}` : undefined,
			observed:
				!!observed && observed.family === address.family && observed.value === address.value,
			temporary: rotating,
			family: address.family
		});
	};
	const addEach = (entries: string[], rotating: boolean) => {
		for (const entry of entries) {
			const slash = entry.indexOf('/');
			const address = parseAddress(slash < 0 ? entry : entry.slice(0, slash));
			if (address) {
				add(address, slash < 0 ? undefined : (parseNetwork(entry) ?? undefined), rotating);
			}
		}
	};
	addEach(reported, false);
	addEach(temporary, true);
	if (observed) {
		add(observed);
	}
	return out;
}

/**
 * pinStartsChecked is where the certificate pin starts: the host's own
 * stable interface addresses, which under NAT are what target hosts see,
 * including a bare one an older client sent without its link. An address
 * only the server saw is the NAT's, and a temporary one is gone within a
 * day, so neither starts checked.
 */
export function pinStartsChecked(candidate: SourceCandidate): boolean {
	return !candidate.temporary && (!candidate.observed || candidate.link !== undefined);
}

/**
 * lockStartsChecked is where the retrieval lock starts: the address this
 * server saw, the only one it can check, even when that address rotates.
 */
export function lockStartsChecked(candidate: SourceCandidate): boolean {
	return candidate.observed;
}

/** floorFor is the axis's shortest permitted prefix for a family. */
function floorFor(policy: SourceAddressAxisResponse, family: 4 | 6): number {
	return family === 4 ? policy.max_expansion_ipv4 : policy.max_expansion_ipv6;
}

/**
 * subnetFor is the subnet a candidate's row is formed on: the host's
 * reported link when it is within the ceiling, the widest network the
 * ceiling allows around the address when the link is wider, or the single
 * host when no link was reported.
 */
export function subnetFor(candidate: SourceCandidate, policy: SourceAddressAxisResponse): string {
	const address = parseAddress(candidate.address);
	if (!address) {
		return candidate.address;
	}
	const link = candidate.link ? parseNetwork(candidate.link) : null;
	if (!link) {
		return `${candidate.address}/${familyBits(address.family)}`;
	}
	const bits = Math.max(link.bits, floorFor(policy, address.family));
	return formatNetwork({
		family: address.family,
		value: mask(address.value, bits, address.family),
		bits
	});
}

/**
 * defaultNetwork is an address's own prefilled network: the configured
 * default prefix around it (the single host unless configured otherwise),
 * or the reported link when that is narrower.
 */
export function defaultNetwork(
	candidate: SourceCandidate,
	policy: SourceAddressAxisResponse
): string {
	const address = parseAddress(candidate.address);
	if (!address) {
		return candidate.address;
	}
	const configured = address.family === 4 ? policy.default_prefix_ipv4 : policy.default_prefix_ipv6;
	const link = candidate.link ? parseNetwork(candidate.link) : null;
	const bits = Math.max(configured || familyBits(address.family), link?.bits ?? 0);
	return formatNetwork({
		family: address.family,
		value: mask(address.value, bits, address.family),
		bits
	});
}

/** linkKey is the row a candidate belongs to: its masked link, or its host. */
function linkKey(candidate: SourceCandidate): string {
	const link = candidate.link ? parseNetwork(candidate.link) : null;
	if (link) {
		return formatNetwork(link);
	}
	return `${candidate.address}/${familyBits(candidate.family)}`;
}

/**
 * sourceRows puts the candidates on one reported link into one row group,
 * in the order each link first appears, so a host's addresses read as a
 * network and its hosts rather than as a flat list.
 */
export function sourceRows(candidates: SourceCandidate[]): SourceRow[] {
	const rows: SourceRow[] = [];
	for (const candidate of candidates) {
		const key = linkKey(candidate);
		const row = rows.find((r) => r.key === key);
		if (row) {
			row.members.push(candidate);
			row.lone = false;
		} else {
			rows.push({ key, lone: candidate.link === undefined, members: [candidate] });
		}
	}
	return rows;
}

/** axisRows seeds one axis's settings for every row group. */
export function axisRows(
	rows: SourceRow[],
	policy: SourceAddressAxisResponse,
	startsChecked: (candidate: SourceCandidate) => boolean
): AxisRow[] {
	return rows.map((row) => ({
		whole: false,
		value: subnetFor(row.members[0], policy),
		checked: row.members.map(startsChecked),
		values: row.members.map((m) => defaultNetwork(m, policy))
	}));
}

/**
 * sharedPrefix is the leading text every address in a row group shares
 * with its link, cut after the last separator, so the page can dim it and
 * leave the part that tells hosts apart. Empty for a lone address.
 */
export function sharedPrefix(row: SourceRow): string {
	if (row.lone) {
		return '';
	}
	const texts = [...row.members.map((m) => m.address), row.key.split('/')[0]];
	let common = texts[0];
	for (const text of texts.slice(1)) {
		let i = 0;
		while (i < common.length && i < text.length && common[i] === text[i]) {
			i++;
		}
		common = common.slice(0, i);
	}
	const cut = Math.max(common.lastIndexOf(':'), common.lastIndexOf('.'));
	return cut < 0 ? '' : common.slice(0, cut + 1);
}

/**
 * covers reports whether the network written as value holds address. An
 * unparseable value covers nothing.
 */
export function covers(value: string, address: string): boolean {
	const network = parseNetwork(value);
	const parsed = parseAddress(address);
	return !!network && !!parsed && contains(network, parsed);
}

/**
 * checkNetwork applies the server's rules to one row's value, anchored to
 * that row's addresses: like the server, it needs the network to hold one
 * of them, not all. It returns the reason the server would refuse it, or
 * null when it would accept it.
 */
export function checkNetwork(
	value: string,
	anchors: string | string[],
	policy: SourceAddressAxisResponse
): string | null {
	const network = parseNetwork(value);
	if (!network) {
		return 'Not a network. Write it as an address and prefix, such as 10.1.1.0/24.';
	}
	const list = typeof anchors === 'string' ? [anchors] : anchors;
	if (!list.some((anchor) => covers(value, anchor))) {
		return list.length === 1
			? `Does not contain ${list[0]}.`
			: "Contains none of this group's addresses.";
	}
	const floor = floorFor(policy, network.family);
	if (network.bits < floor) {
		return `Wider than the /${floor} this server allows.`;
	}
	const allowed = policy.allowed_networks
		.map(parseNetwork)
		.filter((n): n is ParsedNetwork => n !== null);
	if (allowed.length > 0 && !allowed.some((outer) => within(network, outer))) {
		return 'Outside the networks this server allows.';
	}
	return null;
}

/**
 * collapseNetworks sorts networks as the server stores them (IPv4 first,
 * then by address, widest first) and drops any that sit inside one already
 * kept. Unparseable values are skipped; checkNetwork reports them.
 */
export function collapseNetworks(values: string[]): string[] {
	const parsed = values.map(parseNetwork).filter((n): n is ParsedNetwork => n !== null);
	parsed.sort((a, b) => {
		if (a.family !== b.family) {
			return a.family - b.family;
		}
		if (a.value !== b.value) {
			return a.value < b.value ? -1 : 1;
		}
		return a.bits - b.bits;
	});
	const kept: ParsedNetwork[] = [];
	for (const n of parsed) {
		if (!kept.some((outer) => within(n, outer))) {
			kept.push(n);
		}
	}
	return kept.map(formatNetwork);
}

/** addressCount says how many addresses a network covers, in words. */
export function addressCount(value: string): string | null {
	const network = parseNetwork(value);
	if (!network) {
		return null;
	}
	const hostBits = familyBits(network.family) - network.bits;
	if (hostBits === 0) {
		return '1 address';
	}
	if (hostBits > 32) {
		return `2^${hostBits} addresses`;
	}
	return `${(2 ** hostBits).toLocaleString('en-US')} addresses`;
}
