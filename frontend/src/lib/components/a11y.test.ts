import { render } from '@testing-library/svelte';
import { axe, toHaveNoViolations } from 'jest-axe';
import { createRawSnippet } from 'svelte';
import { describe, expect, it, vi } from 'vitest';

import type {
	CertificateRecord,
	DeniedRequest,
	IdentityEchoPayload,
	ServiceEnrollment
} from '#lib/api/types.js';

import AccessDenied from './AccessDenied.svelte';
import AccountHoldersPanel from './AccountHoldersPanel.svelte';
import Alert from './Alert.svelte';
import AppRail from './AppRail.svelte';
import AuditTimeline from './AuditTimeline.svelte';
import BrandMark from './BrandMark.svelte';
import ConfigProse from './ConfigProse.svelte';
import Button from './Button.svelte';
import CertRow from './CertRow.svelte';
import ConfirmModal from './ConfirmModal.svelte';
import CopyableId from './CopyableId.svelte';
import DeniedRow from './DeniedRow.svelte';
import DetailRow from './DetailRow.svelte';
import DetailToggle from './DetailToggle.svelte';
import EchoClaimValue from './EchoClaimValue.svelte';
import EchoResult from './EchoResult.svelte';
import EmptyState from './EmptyState.svelte';
import ExpireCodeAction from './ExpireCodeAction.svelte';
import FilterChip from './FilterChip.svelte';
import FilterGroup from './FilterGroup.svelte';
import Footer from './Footer.svelte';
import Icon from './Icon.svelte';
import KeyGroupSuggestions from './KeyGroupSuggestions.svelte';
import KeyStatusBadge from './KeyStatusBadge.svelte';
import ListStatus from './ListStatus.svelte';
import LoadingBlock from './LoadingBlock.svelte';
import LoadMoreFooter from './LoadMoreFooter.svelte';
import NSSDirectoryRef from './NSSDirectoryRef.svelte';
import NSSEntryMarks from './NSSEntryMarks.svelte';
import NSSMembershipAdded from './NSSMembershipAdded.svelte';
import NSSServedVerdict from './NSSServedVerdict.svelte';
import NSSStateBadge from './NSSStateBadge.svelte';
import NSSViewSwitch from './NSSViewSwitch.svelte';
import MonoChip from './MonoChip.svelte';
import OptionDiffList from './OptionDiffList.svelte';
import PageHeading from './PageHeading.svelte';
import PageSection from './PageSection.svelte';
import PageShell from './PageShell.svelte';
import RailGroup from './RailGroup.svelte';
import RailItem from './RailItem.svelte';
import RailUserMenu from './RailUserMenu.svelte';
import RedemptionHistory from './RedemptionHistory.svelte';
import SearchInput from './SearchInput.svelte';
import SecretPanel from './SecretPanel.svelte';
import SectionLabel from './SectionLabel.svelte';
import Switch from './Switch.svelte';
import ServiceAccountRow from './ServiceAccountRow.svelte';
import ServiceCodeDetail from './ServiceCodeDetail.svelte';
import ServiceCodeFacts from './ServiceCodeFacts.svelte';
import ServiceCodeRow from './ServiceCodeRow.svelte';
import SimplifiedHint from './SimplifiedHint.svelte';
import SourceAddressTable from './SourceAddressTable.svelte';
import StatusBadge from './StatusBadge.svelte';
import ThemeToggle from './ThemeToggle.svelte';
import TypeBadge from './TypeBadge.svelte';
import TypeChip from './TypeChip.svelte';

expect.extend(toHaveNoViolations);

// One axe pass over every component the app renders.
//
// This is the file the CI job named "a11y" was believed to be running. It was
// not: the job ran the whole vitest suite, of which exactly one file —
// ConsentModal.a11y.test.ts — asserted anything about accessibility, so
// thirty-odd components had never been checked by anything at all. The audit
// that produced this file found a Level A defect in TypeBadge that a single
// axe() call would have caught on the commit that introduced it.
//
// Adding a component here is not optional. A component with no case is a
// component nothing checks, so the roster test at the bottom fails the build
// when one appears in this directory without an entry above it.

const now = new Date('2026-08-22T12:00:00Z');

/** echoPayload is a claims echo with every section the result can show. */
const echoPayload: IdentityEchoPayload = {
	claims: {
		sub: 's',
		upn: 'alice@example.com',
		groups: ['ssh-admins'],
		iss: 'https://idp.example.com'
	},
	claim_sources: { sub: 'id_token', upn: 'id_token', groups: 'userinfo', iss: 'id_token' },
	userinfo: 'used',
	mapping: { subject: 'sub', username: 'preferred_username', groups: 'groups' },
	fields: [
		{ field: 'subject', claim: 'sub', required: true, status: 'resolved', list: false, value: 's' },
		{
			field: 'username',
			claim: 'preferred_username',
			required: true,
			status: 'missing',
			list: false
		}
	],
	sign_in: { allowed: false, reason: 'missing the configured username claim' },
	suggestions: [{ field: 'username', claim: 'upn', reason: 'a string', yaml: 'username: upn' }],
	admin_group_candidates: ['ssh-admins'],
	not_mappable: [
		{ claim: 'roles', source: 'access_token', value: ['ops'], reason: 'access token' }
	],
	protocol_claims: ['iss'],
	issued_at: '2026-10-21T09:00:00Z'
};

/** text is a `children` snippet holding one string, for the wrappers that take one. */
function text(content: string) {
	return createRawSnippet(() => ({ render: () => `<span>${content}</span>` }));
}

function cert(overrides: Partial<CertificateRecord> = {}): CertificateRecord {
	return {
		id: 'cert-1',
		type: 'user',
		serial_number: '1',
		key_id: 'key-1',
		principals: 'alice',
		public_key_fingerprint: 'SHA256:abc',
		issued_at: '2026-08-22T10:00:00Z',
		expires_at: '2026-08-22T18:00:00Z',
		decided_by_username: 'alice',
		decided_by_email: 'alice@example.com',
		reported_username: 'alice',
		reported_hostname: 'alice-laptop',
		...overrides
	};
}

function denial(overrides: Partial<DeniedRequest> = {}): DeniedRequest {
	return {
		id: 'dec-1',
		certificate_request_id: 'req-1',
		type: 'pam',
		decided_at: '2026-08-02T10:00:00Z',
		reported_username: 'deploy',
		reported_hostname: 'rack07',
		pam_service: 'sudo',
		tty: 'pts/3',
		remote_host: '10.1.2.9',
		...overrides
	};
}

function enrollment(overrides: Partial<ServiceEnrollment> = {}): ServiceEnrollment {
	return {
		id: 'enr-1',
		service_account: 'svc-deploy',
		approved_by_username: 'alice',
		certificate_request_id: 'req-1',
		principals: ['svc-deploy'],
		key_id: 'svc-deploy/req-1',
		public_key_fingerprint: 'SHA256:abc',
		options: { extensions: [], no_touch_required: false },
		certificate_valid_seconds: 3600,
		created_at: '2026-08-20T12:00:00Z',
		expires_at: '2026-11-20T12:00:00Z',
		first_redeemed_at: '2026-08-22T10:00:00Z',
		last_retrieved_at: '2026-08-22T10:00:00Z',
		retrieval_count: 12,
		...overrides
	};
}

/**
 * The element to mount into, for the few components that are only valid
 * inside a particular parent.
 *
 * `DetailRow` is a `dt`/`dd` pair, which ARIA requires to be inside a `dl` —
 * all four call sites do exactly that, so rendering one bare here would fail
 * the sweep on the harness rather than on the component.
 */
const parents: Record<string, string> = { DetailRow: 'dl' };

/**
 * Every component, in the state a reader actually meets.
 *
 * Deliberately the interesting state rather than the empty one: a busy
 * button carries a different set of attributes from an idle one. Where a component has two shapes worth
 * separating — a rail item collapsed and expanded, an alert that warns and
 * one that errors — both are listed.
 *
 * `any` for the component slot: these are thirty-odd unrelated Svelte
 * components in one array, so their only common supertype is the one that
 * accepts all of them.
 */
const cases: [string, any, Record<string, unknown>][] = [
	[
		'AccessDenied',
		AccessDenied,
		{ requirement: 'The Directory needs the admin role.', testid: 'directory-access-denied' }
	],
	['AccountHoldersPanel', AccountHoldersPanel, { enrollmentId: 'enr-1' }],
	['Alert (info)', Alert, { children: text('Loading request…') }],
	['Alert (warning)', Alert, { variant: 'warning', title: 'Certificate verification is off' }],
	['Alert (error)', Alert, { variant: 'error', title: 'That did not go through' }],
	['Alert (error, retry)', Alert, { variant: 'error', title: 'Could not load', onretry: vi.fn() }],
	['AppRail', AppRail, { onsignout: vi.fn() }],
	['AppRail (collapsed)', AppRail, { collapsed: true, onsignout: vi.fn() }],
	['AuditTimeline', AuditTimeline, { events: [] }],
	[
		'AuditTimeline (source link)',
		AuditTimeline,
		// Under `props`: `events` is also the name of a mount option, so a
		// bare object with a second prop beside it reads as options.
		{
			props: {
				events: [
					{
						id: 'evt-1',
						created_at: '2026-10-12T09:00:00Z',
						action: 'cert.request_refused_network',
						system: true,
						detail: { source_ip: '203.0.113.9' }
					}
				],
				sourceHref: (ip: string) => `/admin/audit?source_ip=${ip}`
			}
		}
	],
	['ConfigProse', ConfigProse, { text: 'Served until nss.tombstone_retention ends.' }],
	['BrandMark', BrandMark, { size: 22 }],
	['Button (primary)', Button, { children: text('Approve') }],
	['Button (ghost)', Button, { variant: 'ghost', children: text('Cancel') }],
	['Button (busy)', Button, { busy: true, children: text('Signing…') }],
	['CertRow', CertRow, { cert: cert(), now, href: '/certs/cert-1' }],
	[
		'ConfirmModal',
		ConfirmModal,
		{
			title: 'Retire this code?',
			confirmLabel: 'Retire',
			busyLabel: 'Retiring…',
			onconfirm: vi.fn(),
			oncancel: vi.fn(),
			children: text('The code stops working immediately.')
		}
	],
	[
		'ConfirmModal (reasonless)',
		ConfirmModal,
		{
			title: 'Run a live sync now?',
			reasonless: true,
			confirmLabel: 'Sync now',
			busyLabel: 'Running…',
			onconfirm: vi.fn(),
			oncancel: vi.fn(),
			children: text('A live pass can disable an account.')
		}
	],
	[
		'ConfirmModal (typed)',
		ConfirmModal,
		{
			title: 'Revoke this key?',
			reasonless: true,
			confirmText: 'nss_k7m4qp2x',
			confirmTextNoun: 'the key id',
			confirmLabel: 'Revoke',
			busyLabel: 'Revoking…',
			onconfirm: vi.fn(),
			oncancel: vi.fn(),
			children: text('Neither secret is accepted again.')
		}
	],
	['CopyableId', CopyableId, { value: 'cert-1', label: 'Request' }],
	['DetailToggle', DetailToggle, {}],
	[
		'EchoClaimValue (list)',
		EchoClaimValue,
		{ name: 'groups', value: Array.from({ length: 12 }, (_, i) => `g${i}`) }
	],
	['EchoClaimValue (object)', EchoClaimValue, { name: 'realm', value: { roles: ['admin'] } }],
	['EchoResult', EchoResult, { payload: echoPayload }],
	['EmptyState', EmptyState, { icon: 'certificate-off', title: 'No certificates yet' }],
	[
		'EmptyState (with action)',
		EmptyState,
		{
			icon: 'filter-off',
			title: 'No certificates match',
			children: text('Nothing matches the filters above.'),
			action: text('Clear filters')
		}
	],
	['DeniedRow', DeniedRow, { denial: denial(), now }],
	['DetailRow', DetailRow, { label: 'Principals', children: text('alice') }],
	['ExpireCodeAction', ExpireCodeAction, { expire: vi.fn(), onexpired: vi.fn() }],
	['FilterChip', FilterChip, { label: 'User', icon: 'id-badge', selected: true, onclick: vi.fn() }],
	[
		'FilterGroup',
		FilterGroup,
		{
			label: 'Type',
			selected: '',
			onselect: vi.fn(),
			options: [
				{ value: '', label: 'All', icon: 'filter-off' },
				{ value: 'user', label: 'User', icon: 'id-badge' }
			]
		}
	],
	// Both forms render here (no Tailwind in jsdom), so this pass also holds
	// the below-`sm` select to axe's select-name rule: it must be named by
	// its visible label, with a selection that is not the "any" option.
	[
		'FilterGroup (select, narrowed)',
		FilterGroup,
		{
			label: 'Outcome',
			selected: 'denied',
			onselect: vi.fn(),
			options: [
				{ value: 'approved', label: 'Approved', icon: 'circle-check' },
				{ value: 'denied', label: 'Denied', icon: 'circle-x' },
				{ value: '', label: 'Both', icon: 'filter-off' }
			]
		}
	],
	['Footer', Footer, {}],
	['Icon (decorative)', Icon, { name: 'certificate' }],
	['Icon (labelled)', Icon, { name: 'certificate', ariaLabel: 'Certificate' }],
	// With no signed-in fleet key admin it reads nothing and lists the
	// session's own groups, which is the state worth sweeping offline.
	['KeyGroupSuggestions', KeyGroupSuggestions, { id: 'nss-key-groups' }],
	['KeyStatusBadge (rotating)', KeyStatusBadge, { status: 'rotating' }],
	['KeyStatusBadge (revoked)', KeyStatusBadge, { status: 'revoked' }],
	['ListStatus', ListStatus, { message: '12 certificates found.' }],
	[
		'LoadMoreFooter',
		LoadMoreFooter,
		{
			summary: '25 shown, 25 older not loaded',
			hasMore: true,
			busy: false,
			error: null,
			errorTitle: 'Could not load more users',
			onmore: vi.fn(),
			testid: 'users'
		}
	],
	[
		'LoadMoreFooter (last page)',
		LoadMoreFooter,
		{
			summary: '50 shown',
			hasMore: false,
			busy: false,
			error: null,
			errorTitle: 'Could not load more users',
			onmore: vi.fn(),
			testid: 'users'
		}
	],
	[
		'LoadMoreFooter (failed)',
		LoadMoreFooter,
		{
			summary: '25 shown, 25 older not loaded',
			hasMore: true,
			busy: false,
			error: 'The server did not answer.',
			errorTitle: 'Could not load more users',
			onmore: vi.fn(),
			testid: 'users'
		}
	],
	// Only the labelled case. The bars are gated behind 300ms and are
	// `aria-hidden` when they do arrive, so an unlabelled LoadingBlock hands
	// axe an empty container and a passing case that checked nothing. The
	// label is the part that reaches a reader; LoadingBlock.test.ts covers
	// the gate and the aria-hidden.
	['LoadingBlock', LoadingBlock, { shape: 'lines', label: 'Loading your account…' }],
	['MonoChip', MonoChip, { children: text('10.1.2.9') }],
	['NSSDirectoryRef', NSSDirectoryRef, { section: 'probe' }],
	[
		'NSSEntryMarks',
		NSSEntryMarks,
		{
			kind: 'account',
			state: 'withheld',
			withheldAt: '2026-08-20T12:00:00Z',
			withheldReason: 'uid 10001 is also carried by uid=bob2',
			uid: 10001,
			gid: 5000,
			pendingUid: 20001,
			pendingSince: '2026-08-21T12:00:00Z'
		}
	],
	[
		'NSSServedVerdict (served)',
		NSSServedVerdict,
		{ kind: 'account', served: true, status: 'disabled' }
	],
	[
		'NSSServedVerdict (not served)',
		NSSServedVerdict,
		{ kind: 'group', served: false, reason: 'past_retention' }
	],
	['NSSMembershipAdded', NSSMembershipAdded, { at: '2026-08-22T12:00:00Z' }],
	['NSSMembershipAdded (before first import)', NSSMembershipAdded, {}],
	['NSSStateBadge', NSSStateBadge, { state: 'pending' }],
	['NSSViewSwitch', NSSViewSwitch, { current: 'groups' }],
	['OptionDiffList', OptionDiffList, { entries: [], emptyLabel: 'Nothing was trimmed' }],
	['PageHeading', PageHeading, { title: 'Certificate history' }],
	[
		'PageHeading (with back chip)',
		PageHeading,
		{ title: 'Certificate', back: { label: 'All certificates', href: '/admin/certificates' } }
	],
	['PageSection', PageSection, { title: 'Email notifications', children: text('Seven kinds.') }],
	['PageShell', PageShell, { children: text('Page body') }],
	[
		'RailGroup',
		RailGroup,
		{
			label: 'Admin',
			icon: 'shield-lock',
			open: true,
			ontoggle: vi.fn(),
			children: text('rows')
		}
	],
	['RailItem', RailItem, { href: '/dashboard', label: 'Dashboard', icon: 'layout-dashboard' }],
	[
		'RailItem (collapsed)',
		RailItem,
		{ href: '/dashboard', label: 'Dashboard', icon: 'layout-dashboard', collapsed: true }
	],
	['RailUserMenu', RailUserMenu, { identity: 'alice@example.com', onsignout: vi.fn() }],
	['RedemptionHistory', RedemptionHistory, { retrievals: [], total: 0 }],
	['SearchInput', SearchInput, { label: 'Search certificates', onsearch: vi.fn() }],
	[
		'SourceAddressTable',
		SourceAddressTable,
		{
			pin: {
				label: 'Pin',
				title: 'Certificate pin',
				description: 'Written into every certificate this code produces.',
				emptyText: 'none',
				policy: {
					mode: 'optional',
					max_expansion_ipv4: 24,
					max_expansion_ipv6: 64,
					default_prefix_ipv4: 32,
					default_prefix_ipv6: 128,
					allowed_networks: [],
					max_entries: 8
				},
				startsChecked: () => true
			},
			retrieval: {
				label: 'Lock',
				title: 'Retrieval lock',
				description: 'Where this code may be redeemed from.',
				emptyText: 'none',
				policy: {
					mode: 'optional',
					max_expansion_ipv4: 24,
					max_expansion_ipv6: 64,
					default_prefix_ipv4: 32,
					default_prefix_ipv6: 128,
					allowed_networks: [],
					max_entries: 8
				},
				startsChecked: () => false
			},
			candidates: [
				{ address: '10.1.1.5', link: '10.1.1.5/24', observed: false, family: 4 },
				{ address: '10.1.1.6', link: '10.1.1.6/24', observed: false, family: 4 },
				{ address: '203.0.113.9', observed: true, family: 4 }
			]
		}
	],
	[
		'SecretPanel',
		SecretPanel,
		{
			keyId: 'nss_k7m4qp2x',
			secret: 'c2VjcmV0',
			previousExpiresAt: '2026-09-21T12:00:00Z',
			ondismiss: vi.fn()
		}
	],
	['SectionLabel', SectionLabel, { children: text('Filter') }],
	['SectionLabel (labelling a field)', SectionLabel, { for: 'x', children: text('Filter') }],
	[
		'Switch (on)',
		Switch,
		{
			checked: true,
			title: 'Service code created',
			description: 'Sent when a code is created.',
			onchange: () => undefined
		}
	],
	[
		'Switch (off, saving)',
		Switch,
		{ checked: false, title: 'Service code created', onchange: () => undefined, busy: true }
	],
	[
		'ServiceAccountRow',
		ServiceAccountRow,
		{
			account: 'svc-deploy',
			liveCount: 2,
			expiredCount: 1,
			soonSeconds: 604800,
			now,
			onclick: vi.fn()
		}
	],
	['ServiceCodeDetail', ServiceCodeDetail, { enrollment: enrollment(), now }],
	['ServiceCodeFacts', ServiceCodeFacts, { enrollment: enrollment(), approvedBy: 'alice', now }],
	[
		'ServiceCodeRow',
		ServiceCodeRow,
		{ enrollment: enrollment(), now, href: '/service-codes/enr-1' }
	],
	['SimplifiedHint', SimplifiedHint, {}],
	['StatusBadge (pending)', StatusBadge, { status: 'pending' }],
	['StatusBadge (denied)', StatusBadge, { status: 'denied' }],
	['ThemeToggle (icon)', ThemeToggle, {}],
	['ThemeToggle (rail)', ThemeToggle, { variant: 'rail' }],
	['TypeBadge', TypeBadge, { type: 'user' }],
	['TypeBadge (unknown)', TypeBadge, {}],
	['TypeChip', TypeChip, { type: 'service' }]
];

describe('component accessibility', () => {
	for (const [name, Component, props] of cases) {
		it(`should have no axe violations when rendering ${name}`, async () => {
			const { container } = render(Component, props);

			// Re-parent after rendering rather than passing a container to
			// render(): @testing-library/svelte mounts into a div of its own
			// whatever container it is handed, so the wrapper has to be put
			// on afterwards to be the thing axe walks.
			const parent = parents[name.split(' ')[0]];
			let target: HTMLElement = container;
			if (parent) {
				target = document.body.appendChild(document.createElement(parent));
				target.append(...container.childNodes);
			}

			const results = await axe(target);
			expect(results).toHaveNoViolations();
		});
	}
});

describe('component accessibility roster', () => {
	it('should cover every component in this directory', () => {
		// import.meta.glob is resolved by Vite at build time, so this is the
		// real directory listing rather than a copy somebody has to remember
		// to update.
		const found = Object.keys(import.meta.glob('./*.svelte'))
			.map((path) => path.replace('./', '').replace('.svelte', ''))
			.sort();

		// Cases are named "Component" or "Component (state)", so the first
		// word of each names the component it covers.
		const covered = new Set(cases.map(([name]) => name.split(' ')[0]));

		// Covered elsewhere, each for a reason the sweep cannot serve:
		//
		// ConsentModal and its own a11y file — a native modal needs assertions
		// about focus and about Escape being blocked, not one render.
		//
		// ApprovalView, AdminServiceCodeDetail — both fetch on mount and take
		// a detail object big enough that a fixture here would be a second,
		// drifting copy of the one in their own test files. Their own suites
		// render them; see ApprovalView.test.ts and AdminServiceCodeDetail.test.ts.
		//
		// NSSDirectoryPanels: fetches both of its lists on mount, so a render
		// here would sweep a loading state; the Directory page's own suite
		// renders it with fixtures (routes/admin/directory/page.test.ts).
		//
		// NSSEntryList and NSSStoredEntries: the same, each fetches on mount;
		// the viewer's list pages and the Directory page render them with
		// fixtures (routes/admin/nss/*, routes/admin/directory/page.nss.test.ts).
		//
		// NSSEntryHistory: the same; historySuite (#lib/testing/history) runs
		// axe over it with events loaded on both NSS detail pages.
		//
		// NSSKeyAdminList: the same, it fetches on mount; its own suite runs
		// axe over it with rows loaded and with the search field's error.
		covered.add('ConsentModal');
		covered.add('NSSDirectoryPanels');
		covered.add('NSSEntryList');
		covered.add('NSSStoredEntries');
		covered.add('NSSEntryHistory');
		covered.add('NSSKeyAdminList');
		covered.add('ApprovalView');
		covered.add('AdminServiceCodeDetail');

		const uncovered = found.filter((component) => !covered.has(component));
		expect(uncovered).toEqual([]);
	});
});
