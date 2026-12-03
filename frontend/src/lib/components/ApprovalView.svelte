<script lang="ts">
	import { resolve } from '$app/paths';
	import type { RequestDetail, RequestStatus } from '#lib/api/types.js';
	import {
		anyTrimmed,
		approvalBlockedReason,
		criticalOptionDiff,
		extensionDiff,
		type BlockedReason
	} from '#lib/approval.js';
	import Alert from '#lib/components/Alert.svelte';
	import Button from '#lib/components/Button.svelte';
	import CopyableId from '#lib/components/CopyableId.svelte';
	import DetailRow from '#lib/components/DetailRow.svelte';
	import DetailToggle from '#lib/components/DetailToggle.svelte';
	import SimplifiedHint from '#lib/components/SimplifiedHint.svelte';
	import { detail as detailLevel, inDetailScope } from '#lib/detail.svelte.js';
	import Icon from '#lib/components/Icon.svelte';
	import MonoChip from '#lib/components/MonoChip.svelte';
	import OptionDiffList from '#lib/components/OptionDiffList.svelte';
	import PageHeading from '#lib/components/PageHeading.svelte';
	import SectionLabel from '#lib/components/SectionLabel.svelte';
	import SourceAddressTable from '#lib/components/SourceAddressTable.svelte';
	import { sourceCandidates } from '#lib/sourceAddress.js';
	import StatusBadge from '#lib/components/StatusBadge.svelte';
	import TypeChip from '#lib/components/TypeChip.svelte';
	import {
		clockSkewLabel,
		expiryLabel,
		formatCountdown,
		formatDateTime,
		formatDuration
	} from '#lib/format.js';

	// Everything this component shows arrives as props, and both decisions
	// leave as callbacks. Fetching and posting stay in +page.svelte so this
	// can be rendered against a literal RequestDetail in tests — the cases
	// that matter (trimmed options, someone else's request, an
	// already-resolved one, an expired one) are all just different values
	// of `detail`.
	interface Props {
		detail: RequestDetail;
		/** True while an approve or deny call is in flight. */
		busy?: boolean;
		/** A failed approve/deny, as opposed to a failed load. */
		actionError?: string | null;
		/** Set once a decision has been recorded, to replace the buttons. */
		outcome?: 'approved' | 'denied' | null;
		/**
		 * Service accounts this approver may name (for service-type
		 * requests). The server's own list — see
		 * CurrentUserResponse.ApprovableServiceAccounts — so the picker
		 * cannot offer an account the approval would then refuse.
		 */
		serviceAccounts?: string[];
		/**
		 * The subset of serviceAccounts that is the approver's own account
		 * rather than a claimed service account, possible only with
		 * cert_options.service.allow_user_accounts on. Listed apart because
		 * a certificate for your own account is still non-interactive, and
		 * that is the one thing about it a reader is likely to get wrong.
		 */
		userOwnServiceAccounts?: string[];
		/** Selected service account for approval (for service-type requests). */
		selectedServiceAccount?: string | null;
		/**
		 * Optional address every notification about the resulting enrollment
		 * goes to, instead of fanning out to every holder of the service
		 * account (service-type requests only).
		 */
		notificationEmail?: string;
		/** Principals available to this approver (for user-type requests). */
		userPrincipals?: string[];
		/** Selected principals for approval (for user-type requests). */
		selectedPrincipals?: string[];
		/**
		 * Extensions the approver has selected (service-type requests only).
		 * Starts as what the enrollment asked for, NOT as the ceiling:
		 * configuring cert_options.service.extensions makes toggles
		 * available, and must not by itself change what an approval nobody
		 * touched grants.
		 */
		selectedExtensions?: string[];
		/**
		 * The approver's source-address pin networks (service-type
		 * requests, when cert_options.service.source_address.pin is on):
		 * written into every certificate the enrollment produces.
		 */
		sourceAddressPin?: string[];
		/**
		 * The approver's retrieval lock networks (service-type requests,
		 * when cert_options.service.source_address.retrieval is on): where
		 * the code may be redeemed from. Never in a certificate.
		 */
		retrievalNetworks?: string[];
		onapprove: () => void;
		ondeny: () => void;
	}

	let {
		detail,
		busy = false,
		actionError = null,
		outcome = null,
		serviceAccounts = [],
		userOwnServiceAccounts = [],
		selectedServiceAccount = $bindable(),
		notificationEmail = $bindable(''),
		userPrincipals = [],
		// A fallback, like userPrincipals and serviceAccounts above. The prop
		// is declared optional and the approve button reads
		// selectedPrincipals.length, so without one any consumer that omits
		// it crashes the component on render. The approve route always binds
		// it, which is why nothing caught this.
		selectedPrincipals = $bindable([]),
		selectedExtensions = $bindable([]),
		sourceAddressPin = $bindable([]),
		retrievalNetworks = $bindable([]),
		onapprove,
		ondeny
	}: Props = $props();

	// Live region for announcing action outcomes to screen readers.
	let liveMessage = $state('');

	// The approval deadline moves, so it needs a clock that does too. Ten
	// seconds rather than the thirty the list pages use: a console request's
	// budget is deliberately the shortest of the four, and a countdown that
	// lags by half a minute against a two-minute window is worse than none.
	let now = $state(new Date());

	// Seconds left to approve, against that clock. Null when the server
	// sent no deadline.
	const secondsLeft = $derived(
		detail.expires_at
			? Math.floor((new Date(detail.expires_at).getTime() - now.getTime()) / 1000)
			: null
	);
	// Every second in the last minute and a little before it, so the
	// simplified page's countdown reads as one; every ten seconds otherwise.
	const lastMinute = $derived(secondsLeft !== null && secondsLeft <= 70);

	$effect(() => {
		const timer = setInterval(() => (now = new Date()), lastMinute ? 1_000 : 10_000);
		return () => clearInterval(timer);
	});

	// The approval page is one of the pages the detail level covers. At the
	// simplified level it opens with a one-line account of the request and
	// keeps what an approver needs to decide; what an expert compares
	// (ids, keys, process ids, timestamps, the decision record) is
	// advanced-only (DESIGN.md, "Detail levels"). It never changes what is
	// decided: the principal chips stay visible and editable.
	const covered = inDetailScope();
	const simplified = $derived(covered && detailLevel.simplified);

	const extensions = $derived(extensionDiff(detail.requested, detail.granted));
	const criticalOptions = $derived(criticalOptionDiff(detail.requested, detail.granted));
	const narrowed = $derived(anyTrimmed(extensions) || anyTrimmed(criticalOptions));
	const blocked = $derived(approvalBlockedReason(detail));

	// Announce outcomes to screen readers.
	$effect(() => {
		if (outcome === 'approved') {
			liveMessage = 'Certificate approved and is being signed';
		} else if (outcome === 'denied') {
			liveMessage = 'Certificate request denied';
		}
	});

	const hasDecisionRecord = $derived(!!detail.decided_at);
	const isConsoleRequest = $derived(detail.type === 'console');
	const isServiceRequest = $derived(detail.type === 'service');
	const isUserRequest = $derived(detail.type === 'user');
	// The badge follows a decision made on this page. `detail` is the request
	// as loaded and is not read again after a successful decision, so the
	// badge used to say pending under an Approved or Denied alert (#191). A
	// service approval mints its enrollment code at once, which the server
	// records as enrolled; any other approval reads as approved, matching the
	// outcome alert.
	const shownStatus = $derived<RequestStatus>(
		outcome === 'denied'
			? 'denied'
			: outcome === 'approved'
				? isServiceRequest
					? 'enrolled'
					: 'approved'
				: detail.status
	);
	// PAM and console requests authorize a local operation on a host, not an
	// SSH session, and their certificate is shaped entirely by server config:
	// the requesting machine minted a throwaway key and asked for nothing, so
	// the public key, the extension and critical-option sets, and the
	// "less than was requested" comparison carry no decision for the
	// approver. What they need is above: who is acting, as which account, on
	// which machine.
	const isLocalAuth = $derived(detail.type === 'pam' || isConsoleRequest);
	const hasServiceAccounts = $derived(serviceAccounts.length > 0);
	// Split for the picker: claimed accounts read as "an account someone
	// vouched for you on", the approver's own read as "an account that is
	// already yours", and the two want different labels.
	const claimedServiceAccounts = $derived(
		serviceAccounts.filter((account) => !userOwnServiceAccounts.includes(account))
	);
	const offeredOwnAccounts = $derived(
		serviceAccounts.filter((account) => userOwnServiceAccounts.includes(account))
	);
	// Whether what is currently selected is one of the approver's own
	// accounts. The warning is shown on selection rather than always,
	// because it is a fact about the choice being made rather than about
	// the page.
	const ownAccountSelected = $derived(
		!!selectedServiceAccount && userOwnServiceAccounts.includes(selectedServiceAccount)
	);
	const hasPrincipals = $derived(userPrincipals.length > 0);
	// The approver picks which of their accounts the certificate carries for
	// every type but service. For PAM and console the host then matches
	// those principals against the local account, directly or through its
	// principals-map, so which ones go in is the approver's call.
	const picksPrincipals = $derived((isUserRequest || isLocalAuth) && hasPrincipals);
	// The picker replaces the read-only row only while there is a decision
	// to make: a decided, expired or foreign request shows what the server
	// says instead. Once a decision has been sent the chips stay, disabled,
	// so the page keeps showing what was actually chosen.
	const showsPicker = $derived(picksPrincipals && !hasDecisionRecord && !blocked);

	// What the requesting machine says its administrative policy forbids.
	// Self-reported and unverified — rendered as a claim, never used to
	// decide anything — but it is the difference between an approver seeing
	// an extension absent and understanding why.
	const forbiddenByClientPolicy = $derived(detail.client_policy?.forbidden_extensions ?? []);

	// The extension picker is the service type's counterpart to the
	// principal picker, bounded by cert_options.service.extensions — the
	// ceiling the server sends as selectable_extensions. Nothing configured
	// means nothing to select and no picker.
	//
	// Unlike principals, an empty selection is a legitimate outcome and the
	// approve button must not refuse it: a service certificate carrying no
	// extensions is the default posture, not an unfinished form.
	const selectableExtensions = $derived(detail.selectable_extensions ?? []);
	const picksExtensions = $derived(isServiceRequest && selectableExtensions.length > 0);
	const showsExtensionPicker = $derived(picksExtensions && !hasDecisionRecord && !blocked);

	// The two source-address pickers, service type only and only for an
	// axis the server has on. Both offer every address the request carried:
	// the ones the host reported and the one this server saw. They differ
	// in which rows start checked, because they are enforced in different
	// places. The pin is checked by the target host against the address
	// the job connects from, which under NAT is the host's own interface
	// address; the lock is checked by this server against the address it
	// sees, which is the one it saw here. An address the host reported
	// with its link is one of its own interfaces even when this server
	// also saw it (no NAT in between), so the pin starts on it too.
	const sourcePolicy = $derived(isServiceRequest ? detail.source_address_policy : undefined);
	const candidates = $derived(
		sourceCandidates(detail.requested.source_addresses ?? [], detail.source_ip)
	);
	const pinEnabled = $derived(!!sourcePolicy && sourcePolicy.pin.mode !== 'disabled');
	const retrievalEnabled = $derived(!!sourcePolicy && sourcePolicy.retrieval.mode !== 'disabled');
	let pinProblem = $state<string | null>(null);
	let retrievalProblem = $state<string | null>(null);
	// Shown beside Approve, which waits on it: the picker that caused it
	// can be a screen away.
	const sourceProblem = $derived(
		(pinEnabled ? pinProblem : null) ?? (retrievalEnabled ? retrievalProblem : null)
	);

	/** toggleExtension adds extension to the selection or removes it. */
	function toggleExtension(extension: string) {
		selectedExtensions = selectedExtensions.includes(extension)
			? selectedExtensions.filter((e) => e !== extension)
			: [...selectedExtensions, extension];
	}

	/** togglePrincipal adds principal to the selection or removes it. */
	function togglePrincipal(principal: string) {
		selectedPrincipals = selectedPrincipals.includes(principal)
			? selectedPrincipals.filter((p) => p !== principal)
			: [...selectedPrincipals, principal];
	}

	// The short form of the request id, for the corner of the card — enough
	// to tell two requests apart when comparing against a log line. Labelled
	// rather than prefixed with a bare "#", which reads as a colour code.
	// The full id is on the title attribute for anyone who needs all of it.

	// PAM authenticates a single local operation (e.g. `sudo`) to
	// pam_ssoossh, not an interactive SSH session — "requesting an SSH
	// certificate" would misdescribe what's actually being authorized, so
	// the heading says what this type of certificate is for instead (see
	// https://mnestor.github.io/ssoossh/concepts/, PAM).
	// A console login is the bigger grant of the two and reads differently:
	// it authorizes a whole interactive session on the machine, and the
	// person approving it is being asked to vouch for someone standing at a
	// keyboard they cannot see.
	const pageCopy = $derived.by(() => {
		if (detail.type === 'console') {
			return {
				title: 'Approve a console login',
				description:
					'Someone is logging in at this machine\u2019s console. Approving grants an interactive session there, not a single command \u2014 so check that the machine, terminal and account below are the ones in front of you.'
			};
		}
		if (detail.type === 'pam') {
			return {
				title: 'Approve a PAM authentication',
				description:
					"Review before authorizing this local operation. This certificate is for a single sudo (or other PAM) call on the client's machine, not an interactive SSH session."
			};
		}
		return {
			title: 'Approve a certificate request',
			description: 'Review exactly what this certificate will grant before authorizing it.'
		};
	});

	// A console has no remote host. PAM_RHOST arriving non-empty on a
	// request that claims to be one means it is something else — an SSH
	// session, or a caller sending whatever it likes — and that is worth
	// saying outright rather than rendering as one more grey row.
	const remoteHostSuspicious = $derived(isConsoleRequest && !!detail.remote_host);

	// A PAM authentication with no terminal and no remote host is not
	// someone at a keyboard: an interactive sudo has a tty, and a remote one
	// has PAM_RHOST. Neither present usually means a cron job or a service
	// account driving sudo unattended — worth a quiet note, not a warning,
	// since it is ordinary for plenty of deployments.
	const pamLooksHeadless = $derived(
		detail.type === 'pam' && !!detail.pam_service && !detail.tty && !detail.remote_host
	);

	/** One row of the claimed-context block: the caller's own, unauthenticated
	 * account of where and how this operation is happening. `sub` is a
	 * smaller line under the value (machine_id under Host). `mono` renders
	 * the value as plain monospace text instead of a bordered chip, for
	 * values that are not a discrete token — a command line, a version
	 * string, a list of process ids. `plain` renders it as ordinary sans-serif
	 * prose instead — for a value that is neither a token nor code, such as a
	 * platform description (see DESIGN.md: Fira Code is for keys,
	 * fingerprints, principals and other cryptographic data, not prose). */
	interface ClaimedContextRow {
		key: string;
		label: string;
		value: string;
		sub?: string;
		mono?: boolean;
		plain?: boolean;
	}

	// Everything the client and the pam_ssoossh module sent about where and
	// how this request is happening, in the order a reviewer would want to
	// check it: who, running what, from where, as observed by which module.
	// None of it is authenticated — see server/service/hostcontext.go — so
	// every row is rendered as a claim, not a fact, and PAM and console
	// requests share exactly the same block: both are local-auth requests a
	// human is approving on trust in the reporting host.
	const claimedContext = $derived.by((): ClaimedContextRow[] => {
		if (!isLocalAuth && !isUserRequest) {
			return [];
		}
		// A user request reports the same things through the columns its own
		// type uses: the account and machine are local_username and
		// local_hostname rather than the PAM pair, and there is no PAM
		// service or target account to name. Everything else -- the command,
		// the terminal, the platform, the process ids -- is the same field
		// with the same meaning, so it is the same row.
		const account = detail.target_account || detail.local_username;
		const host = detail.hostname || detail.local_hostname;
		const rows: ClaimedContextRow[] = [];
		if (account) {
			rows.push({ key: 'account', label: 'Account', value: account });
		}
		// Omitted when it just repeats the account: PAM_RUSER equal to the
		// target account is the ordinary case (someone sudo-ing to
		// themselves) and adds nothing a second row would explain. The
		// client applies the same rule to SUDO_USER before sending it.
		if (detail.requesting_user && detail.requesting_user !== account) {
			rows.push({ key: 'invoked-by', label: 'Invoked by', value: detail.requesting_user });
		}
		if (detail.process) {
			rows.push({ key: 'command', label: 'Command', value: detail.process, mono: true });
		}
		if (host) {
			rows.push({ key: 'host', label: 'Host', value: host, sub: detail.machine_id });
		}
		if (detail.pam_service) {
			rows.push({ key: 'service', label: 'Service', value: detail.pam_service });
		}
		if (detail.tty) {
			rows.push({ key: 'terminal', label: 'Terminal', value: detail.tty });
		}
		// A console request with a suspicious remote host gets the warning
		// below instead of a plain row — the row would just repeat what the
		// warning already says more usefully.
		if (detail.remote_host && !remoteHostSuspicious) {
			rows.push({ key: 'remote-host', label: 'Remote host', value: detail.remote_host });
		}
		if (detail.os) {
			rows.push({ key: 'platform', label: 'Platform', value: detail.os, plain: true });
		}
		if (detail.client) {
			const value = detail.client_mode
				? `${detail.client} (mode=${detail.client_mode})`
				: detail.client;
			rows.push({ key: 'client', label: 'Client', value, mono: true });
		}
		const processIds: string[] = [];
		if (detail.caller_uid !== undefined) {
			processIds.push(`uid ${detail.caller_uid}`);
		}
		if (detail.caller_gid !== undefined) {
			processIds.push(`gid ${detail.caller_gid}`);
		}
		if (detail.caller_pid !== undefined) {
			processIds.push(`pid ${detail.caller_pid}`);
		}
		if (detail.caller_ppid !== undefined) {
			processIds.push(`ppid ${detail.caller_ppid}`);
		}
		if (processIds.length > 0) {
			rows.push({
				key: 'process-ids',
				label: 'Process ids',
				value: processIds.join(' \u00b7 '),
				mono: true
			});
		}
		return rows;
	});

	// The simplified page's opening line: who asked, running what, on which
	// machine, as three tiles in place of the description and the Account,
	// Command, Host and Requested-from rows. A tile with nothing to say is
	// left out rather than shown empty. Every tile is a claim; the address
	// the server itself saw is not, so it sits with the check by the buttons
	// instead of under the "never verified" caption here.
	const requestLine = $derived.by(() => {
		const account = detail.target_account || detail.local_username;
		const host = detail.hostname || detail.local_hostname;
		return [
			{
				key: 'who',
				label: 'Who',
				value: account ?? ''
			},
			{ key: 'runs', label: 'Runs', value: detail.process ?? '' },
			{ key: 'on', label: 'On', value: host ?? '' }
		].filter((tile) => tile.value);
	});

	// The claimed-context rows a simplified reader keeps (R1). Account,
	// command and host are in the request line; the platform, the client
	// and the process ids are diagnostics.
	const simplifiedContextKeys = new Set(['invoked-by', 'service', 'terminal', 'remote-host']);
	const shownContext = $derived(
		simplified ? claimedContext.filter((row) => simplifiedContextKeys.has(row.key)) : claimedContext
	);

	// Whether the simplified page shows the critical options. It drops them
	// when they change nothing a person needs to weigh. A trimmed one changes
	// what the certificate does, so then the whole list shows, struck through
	// like the extensions: the cut has to be visible before anyone approves
	// (SSOOSSH.md), and the narrowed warning points at it. A granted
	// force-command is the only thing the certificate will run, and approving
	// it as sent is the whole of the approver's choice about it, so it shows
	// too.
	const showCriticalOptionsWhenSimplified = $derived(
		criticalOptions.some((entry) => entry.status === 'trimmed' || entry.label === 'force-command')
	);

	// An expired request has its own notice at the simplified level, both
	// when the server already says so and when the deadline passes with the
	// page open.
	const expired = $derived(
		detail.status === 'expired' ||
			(detail.status === 'pending' && secondsLeft !== null && secondsLeft <= 0)
	);

	// A service certificate's sole principal is the account picked under
	// "Select service account". detail.principals holds the requester's own
	// name and is not what is signed, so the row used to show the wrong
	// account (#192). A decided request reads the account back from the
	// decision; a denied or expired one has none.
	const servicePrincipals = $derived(
		selectedServiceAccount ? [selectedServiceAccount] : (detail.decided_principals ?? [])
	);
	// Whether the account select below is on screen, mirroring the branch
	// that renders it, so the row only points at a control that exists.
	const offersServiceAccount = $derived(
		isServiceRequest && outcome === null && !blocked && !expired && hasServiceAccounts
	);

	// How far the host's own clock (client_time) has drifted from when the
	// server received the request — worth a note past a small tolerance,
	// since ordinary drift is not, but a clock that is minutes off might mean
	// the reporting host is misconfigured or the request is not what it
	// claims to be.
	const hostClockSkew = $derived(
		detail.client_time ? clockSkewLabel(detail.client_time, detail.created_at) : null
	);

	// The one check only the approver can make, said beside the buttons at
	// both levels. Everything above it was reported by the requester and can
	// be invented, so a person sent someone else's link has nothing on the
	// page to catch them but this line. Worded per type, because "you just
	// ran it" means a terminal for a user request, sudo for PAM and a
	// keyboard for a console.
	const requestHost = $derived(detail.hostname || detail.local_hostname || '');
	const onHost = $derived(requestHost ? ` on ${requestHost}` : '');
	const startedCheck = $derived(
		isConsoleRequest
			? `Approve only if you are at the console${onHost} right now and this is your own login.`
			: detail.type === 'pam'
				? `Approve only if you just ran sudo or a similar command yourself${onHost}.`
				: isServiceRequest
					? `Approve only if you just ran ssoossh service enroll yourself${onHost}.`
					: `Approve only if you started this yourself, just now${onHost}.`
	);

	// The two addresses this server saw: the request's and this browser's.
	// A difference is normal (a terminal on another machine, a VPN) and is
	// never a reason the server refuses; it is the one fact here the
	// approver can check rather than take on trust.
	const viewerIP = $derived(detail.viewer_ip ?? '');
	const sameAddress = $derived(!!viewerIP && viewerIP === detail.source_ip);

	// Wording per blocked reason, so the page explains why there is no
	// button rather than just not having one.
	const blockedText: Record<BlockedReason, string> = {
		'not-yours':
			'This request belongs to another account. Only the account that opened it can approve or deny it.',
		'in-progress':
			'This request has already been approved and its certificate is being signed. Nothing further is needed here.',
		'already-resolved': '',
		'no-service-accounts': 'You have no service accounts to approve this for.'
	};

	// What a closed request means depends on how it closed. An approved one
	// needs nothing, so telling its approver to run the client again (which
	// this used to say for every status) made them start a second request.
	const closedText = $derived(
		detail.status === 'approved' || detail.status === 'enrolled'
			? 'This request was already approved and its certificate delivered. There is nothing left to do here.'
			: detail.status === 'denied'
				? 'This request was denied and no certificate was issued. Run the client again if that was a mistake.'
				: detail.status === 'failed'
					? 'Signing this certificate failed. Run the client again to start a new request.'
					: 'This request expired before it was approved. Run the client again to start a new one.'
	);
	const closedApproved = $derived(detail.status === 'approved' || detail.status === 'enrolled');

	// The heading asks for a decision only while one can be made.
	const headingTitle = $derived(
		outcome !== null || blocked || expired ? 'Certificate request' : pageCopy.title
	);

	// After a decision the buttons are replaced by the outcome; focus moves
	// to it so a keyboard reader is not left on an element that is gone.
	let outcomeEl = $state<HTMLDivElement | undefined>(undefined);
	$effect(() => {
		if (outcome !== null) {
			outcomeEl?.focus();
		}
	});
</script>

<!-- No width of its own: PageShell decides that, and this used to cap
     itself at 560px, which left the card hugging the left edge once the
     approval page moved to the app's own width. The controls inside still
     cap themselves — a select or an email field a thousand pixels wide
     looks like a bug. -->
<div class="flex w-full flex-col gap-8">
	<PageHeading title={headingTitle}>
		{#snippet action()}<DetailToggle />{/snippet}
	</PageHeading>

	<!-- One card, not six. An approval is a single decision read straight
	     through, so the frame goes round the whole of it and the groups
	     inside are labels rather than panels. -->
	<div data-testid="approval-view" class="flex flex-col rounded-lg bg-surface p-5">
		<!-- Live region for screen reader announcements of action outcomes. -->
		<div aria-live="polite" aria-atomic="true" class="sr-only">{liveMessage}</div>

		<!-- Status, type and id read together at the top: what state this
		     request is in, what kind it is, and which one it is. -->
		<div class="flex items-center justify-between gap-3 pb-4">
			<div class="flex items-center gap-2">
				<StatusBadge status={shownStatus} testid="request-status" />
				<TypeChip type={detail.type} />
			</div>
			{#if !simplified}
				<CopyableId value={detail.id} label="Request" testid="request-id" />
			{/if}
		</div>

		{#if simplified && requestLine.length > 0}
			<div class="pb-4" data-testid="request-line">
				<div class="flex flex-wrap gap-2">
					{#each requestLine as tile (tile.key)}
						<div class="min-w-0 flex-1 basis-48 rounded-md bg-surface-muted px-3 py-2">
							<div class="text-meta font-semibold tracking-label text-ink-muted uppercase">
								{tile.label}
							</div>
							<div class="font-mono text-base break-all text-ink">{tile.value}</div>
						</div>
					{/each}
				</div>
				<p class="mt-2 text-dense text-ink-muted">Reported by the client and never verified.</p>
			</div>
		{:else}
			<p class="pb-4 text-dense text-ink-muted">{pageCopy.description}</p>
		{/if}

		<dl class="divide-y divide-border-subtle">
			<DetailRow label="Principals">
				{#if isServiceRequest}
					{#if servicePrincipals.length > 0}
						<span class="flex flex-wrap gap-1.5" data-testid="service-principal">
							{#each servicePrincipals as principal, index (index)}
								<MonoChip>{principal}</MonoChip>
							{/each}
						</span>
					{:else if offersServiceAccount}
						<span class="font-sans text-ink-muted" data-testid="service-principal-pending">
							the account you select below
						</span>
					{:else}
						<span class="font-sans text-ink-muted">none</span>
					{/if}
				{:else if showsPicker}
					<!-- The approver's held accounts as toggle chips: pressed ones go
					     into the certificate. In the row itself rather than a section
					     further down, so the value being decided sits where the value
					     is read. -->
					<span
						class="flex flex-wrap items-center gap-1.5"
						role="group"
						aria-label="Principals to include"
					>
						{#each userPrincipals as principal (principal)}
							{@const pressed = selectedPrincipals.includes(principal)}
							<button
								type="button"
								onclick={() => togglePrincipal(principal)}
								aria-pressed={pressed}
								disabled={busy || outcome !== null}
								class="inline-flex min-h-target items-center gap-1 rounded border px-3 font-mono text-xs break-all transition focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:cursor-default"
								class:border-ink={pressed}
								class:bg-ink={pressed}
								class:text-surface={pressed}
								class:border-border-control={!pressed}
								class:text-ink-muted={!pressed}
								class:hover:bg-surface-muted={!pressed && !busy && outcome === null}
							>
								{#if pressed}<Icon name="check" size="xs" />{/if}
								{principal}
							</button>
						{/each}
						<span class="font-sans text-ink-muted">select the accounts to include</span>
					</span>
				{:else if detail.principals.length > 0}
					<span class="flex flex-wrap gap-1.5">
						<!-- Keyed by position: a request carries whatever the client sent,
					     and nothing guarantees those values are distinct. -->
						{#each detail.principals as principal, index (index)}
							<MonoChip>{principal}</MonoChip>
						{/each}
					</span>
				{:else}
					<span class="font-sans text-ink-muted">none</span>
				{/if}
			</DetailRow>
			<!-- The claimed context: everything the client and the pam_ssoossh
			     module reported about who is doing this and where, for PAM and
			     console requests alike. None of it is authenticated — the row
			     labels and the "reported by the client" tag say so rather than
			     presenting any of it as fact. Their value is that they let a
			     human notice "I am at my desk, why is there a console login on
			     rack07" — not that they authorize anything. -->
			{#each shownContext as row (row.key)}
				<DetailRow label={row.label} mono={row.mono}>
					<span class="flex flex-col gap-0.5">
						<span class="flex flex-wrap items-center gap-1.5">
							{#if row.mono || row.plain}
								<span>{row.value}</span>
							{:else}
								<MonoChip>{row.value}</MonoChip>
							{/if}
							<span class="font-sans text-ink-muted">reported by the client</span>
						</span>
						{#if row.sub}
							<span class="font-mono text-meta text-ink-muted">{row.sub}</span>
						{/if}
					</span>
				</DetailRow>
			{/each}
			{#if isLocalAuth && detail.client_time && (!simplified || hostClockSkew)}
				<DetailRow label="Host clock">
					<span class="flex flex-wrap items-center gap-1.5">
						<span>{formatDateTime(detail.client_time)}</span>
						<span class="font-sans text-ink-muted">reported by the client</span>
						{#if hostClockSkew}
							<span class="text-trimmed">{hostClockSkew}</span>
						{/if}
					</span>
				</DetailRow>
			{/if}
			{#if isLocalAuth && (detail.trusted_ca_fingerprints ?? []).length > 0 && !simplified}
				<DetailRow label="Host trusts">
					<span class="flex flex-col items-start gap-1.5">
						{#each detail.trusted_ca_fingerprints ?? [] as fingerprint, index (index)}
							<MonoChip>{fingerprint}</MonoChip>
						{/each}
					</span>
				</DetailRow>
			{/if}
			<DetailRow label="Valid for">{formatDuration(detail.valid_seconds)}</DetailRow>
			{#if !simplified}
				<DetailRow label="Requested from">
					<MonoChip>{detail.source_ip}</MonoChip>
				</DetailRow>
			{/if}
			<!-- Suppressed once the claimed-context block is showing: that
			     block names the same account and machine as its own rows, and
			     carries a Client row of its own for the reporting binary. -->
			{#if (detail.local_username || detail.local_hostname) && claimedContext.length === 0 && !simplified}
				<DetailRow label="Client" mono>
					{detail.local_username}{detail.local_username && detail.local_hostname
						? '@'
						: ''}{detail.local_hostname}
				</DetailRow>
			{/if}
			{#if (detail.requested.source_addresses ?? []).length > 0 && !simplified}
				<DetailRow label="Registered IPs">
					<span class="flex flex-wrap gap-1.5">
						{#each detail.requested.source_addresses ?? [] as address, index (index)}
							<MonoChip>{address}</MonoChip>
						{/each}
					</span>
				</DetailRow>
			{/if}
			{#if !simplified}
				<DetailRow label="Requested at">{formatDateTime(detail.created_at)}</DetailRow>
			{/if}
			{#if detail.expires_at && !detail.already_closed && !simplified}
				<!-- The server's deadline, not a guess: a request is approvable
				     for its own type's budget and is refused after it. Shown so a
				     slow sign-in is distinguishable from a request that has
				     already died, which is the difference between "click
				     approve" and "start again at the machine". -->
				<DetailRow label="Approvable until">
					{formatDateTime(detail.expires_at)} ({expiryLabel(detail.expires_at, now)})
				</DetailRow>
			{/if}
			{#if !isLocalAuth && !simplified}
				<DetailRow label="Public key" mono>{detail.public_key}</DetailRow>
			{/if}
		</dl>

		<!-- The granted set, not the requested set. Options this deployment does
		     not permit are trimmed rather than rejected, so the two can differ and
		     the difference has to be visible before anyone approves
		     (SSOOSSH.md, Invariants). Omitted for PAM and console requests,
		     where nothing was requested by a person: see isLocalAuth. -->
		<div class="mt-6 space-y-6">
			{#if !isLocalAuth}
				<div>
					<SectionLabel>Extensions this certificate will carry</SectionLabel>
					{#if forbiddenByClientPolicy.length > 0}
						<!-- The reason, not merely a shorter list. Without this the
						     approver sees an extension simply missing and cannot tell
						     a requester's own opt-out from a rule imposed on their
						     machine — which is the whole point of the assertion.
						     Worded as a claim because that is what it is: the
						     requesting machine said so, and nothing verified it. -->
						<p class="mb-2 text-xs text-ink-muted" data-testid="client-policy-forbidden">
							The requesting machine reports that its administrative policy forbids
							{#each forbiddenByClientPolicy as extension, i (extension)}<code class="font-mono">
									{extension}
								</code>{#if i < forbiddenByClientPolicy.length - 1},
								{/if}{/each}. It was not requested for that reason.
						</p>
					{/if}
					{#if showsExtensionPicker}
						<!-- Same toggle-button group as the principal picker above,
						     deliberately: this is the same kind of choice and should
						     not look like a new mechanism. What differs is that an
						     empty selection is allowed, and that nothing is
						     preselected beyond what the enrollment itself asked
						     for. -->
						<span
							class="flex flex-wrap items-center gap-1.5"
							role="group"
							aria-label="Extensions to include"
						>
							{#each selectableExtensions as extension (extension)}
								{@const pressed = selectedExtensions.includes(extension)}
								<button
									type="button"
									onclick={() => toggleExtension(extension)}
									aria-pressed={pressed}
									disabled={busy || outcome !== null}
									class="inline-flex min-h-target items-center gap-1 rounded border px-3 font-mono text-xs break-all transition focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:cursor-default"
									class:border-ink={pressed}
									class:bg-ink={pressed}
									class:text-surface={pressed}
									class:border-border-control={!pressed}
									class:text-ink-muted={!pressed}
									class:hover:bg-surface-muted={!pressed && !busy && outcome === null}
								>
									{#if pressed}<Icon name="check" size="xs" />{/if}
									{extension}
								</button>
							{/each}
							<span class="font-sans text-ink-muted">
								select the extensions to include; none is a valid choice
							</span>
						</span>
					{:else}
						<OptionDiffList entries={extensions} emptyLabel="No extensions requested." />
					{/if}
				</div>

				{#if !simplified || showCriticalOptionsWhenSimplified}
					<div>
						<SectionLabel>Critical options</SectionLabel>
						<OptionDiffList entries={criticalOptions} emptyLabel="No critical options requested." />
					</div>
				{/if}
			{/if}

			{#if remoteHostSuspicious}
				<Alert
					variant="warning"
					title="This does not look like a console"
					testid="console-remote-host-warning"
				>
					The request says it is a console login, but it also reports a remote host (<span
						class="font-mono"
					>
						{detail.remote_host}
					</span>). A console has nobody connecting to it over the network. Treat this as a login
					you did not start unless you know otherwise.
				</Alert>
			{/if}

			{#if pamLooksHeadless}
				<!-- Not a warning: plenty of deployments run sudo unattended on
				     purpose. Just worth naming, since the approver otherwise has
				     to notice the absence of two rows themselves. -->
				<p class="text-dense text-ink-muted" data-testid="pam-headless-note">
					No terminal and no remote host: this looks like a script or a service, not a person at a
					keyboard.
				</p>
			{/if}

			{#if narrowed && !isLocalAuth}
				<Alert variant="warning" title="Less than was requested" testid="narrowed-warning">
					This server does not permit everything the client asked for. The struck-through entries
					above will not be in the certificate.
				</Alert>
			{/if}

			<!-- Advanced only (R3): who decided is history, and the
			     certificate page keeps it at both levels. -->
			{#if hasDecisionRecord && !simplified}
				<div>
					<SectionLabel>Decision record</SectionLabel>
					<dl class="divide-y divide-border-subtle">
						<DetailRow label="Decision">{detail.decided_by_outcome}</DetailRow>
						<DetailRow label="Decided by">
							{detail.decided_by_username || detail.decided_by_subject || 'Unknown'}
						</DetailRow>
						{#if detail.decided_by_email}
							<DetailRow label="Email">{detail.decided_by_email}</DetailRow>
						{/if}
						{#if detail.decided_source_ip}
							<DetailRow label="From IP" mono>{detail.decided_source_ip}</DetailRow>
						{/if}
						{#if detail.decided_at}
							<DetailRow label="Decided at">{formatDateTime(detail.decided_at)}</DetailRow>
						{/if}
					</dl>
				</div>
			{/if}
		</div>

		<div class="mt-6 border-t border-border-subtle pt-5">
			{#if outcome !== null}
				<div bind:this={outcomeEl} tabindex="-1" data-testid="outcome">
					{#if outcome === 'approved'}
						<Alert variant="info" inset title="Approved" testid="outcome-approved">
							The certificate is being signed and will reach the waiting client on its own
							connection — you can close this page.
						</Alert>
					{:else}
						<Alert variant="warning" title="Denied" testid="outcome-denied">
							The waiting client has been told, and no certificate was issued.
						</Alert>
					{/if}
				</div>
			{:else if expired && blocked !== 'not-yours'}
				<!-- Both levels: a deadline that passes with the page open used to
				     leave Approve live at the advanced level, and pressing it only
				     brought back the server's refusal. -->
				<Alert variant="warning" testid="expired-notice">
					This request expired before it was approved. Run the client again.
				</Alert>
			{:else if isServiceRequest && !hasServiceAccounts}
				<Alert variant="warning" testid="blocked-no-service-accounts">
					{blockedText['no-service-accounts']}
				</Alert>
			{:else if blocked === 'already-resolved'}
				<Alert
					variant={closedApproved ? 'info' : 'warning'}
					inset
					testid="blocked-already-resolved"
				>
					{closedText}
				</Alert>
			{:else if blocked}
				<Alert
					variant={blocked === 'in-progress' ? 'info' : 'warning'}
					inset
					testid="blocked-{blocked}"
				>
					{blockedText[blocked]}
				</Alert>
			{:else}
				<div class="space-y-3">
					{#if isServiceRequest}
						<div>
							<SectionLabel>Select service account</SectionLabel>
							<div class="flex flex-col gap-2.5">
								<label class="flex max-w-[420px] flex-col gap-1">
									<span class="text-dense text-ink-muted">Account</span>
									<select
										bind:value={selectedServiceAccount}
										aria-label="Service account to approve for"
										data-testid="service-account-select"
										class="min-h-target rounded-md border border-border-control bg-surface px-3 py-2 text-dense text-ink hover:bg-surface-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
									>
										<option value="">Select an account...</option>
										<!-- Grouped only when there is something to
										     separate: with no own accounts offered,
										     a single "Service accounts" heading over
										     the whole list is noise. -->
										{#if offeredOwnAccounts.length === 0}
											{#each serviceAccounts as account (account)}
												<option value={account}>{account}</option>
											{/each}
										{:else}
											{#if claimedServiceAccounts.length > 0}
												<optgroup label="Service accounts">
													{#each claimedServiceAccounts as account (account)}
														<option value={account}>{account}</option>
													{/each}
												</optgroup>
											{/if}
											<optgroup label="Your own accounts (non-interactive)">
												{#each offeredOwnAccounts as account (account)}
													<option value={account}>{account}</option>
												{/each}
											</optgroup>
										{/if}
									</select>
								</label>

								<!-- Said before the button is pressed, because
								     "a certificate for my own account" is easy to
								     read as "a certificate I can log in with". It
								     is not: what is approved is a service
								     certificate, shaped by cert_options.service,
								     and the extensions it will carry are listed
								     above — no permit-pty in the default set, so
								     no shell. -->
								{#if ownAccountSelected}
									<Alert variant="warning" testid="own-account-notice">
										<strong class="font-mono">{selectedServiceAccount}</strong> is your own account,
										not a service account. This still approves a
										<strong>service certificate</strong>: a reusable enrollment code for an
										unattended job such as a cron task. It carries only the service options listed
										above — not the interactive options a user certificate gets — so it is not a way
										to sign in as yourself.
									</Alert>
								{:else if offeredOwnAccounts.length > 0}
									<p class="text-meta text-ink-muted" data-testid="own-account-hint">
										Accounts under "Your own accounts" still approve a service certificate for an
										unattended job, with the service options above rather than the interactive ones.
									</p>
								{/if}
								<!-- Offered here because this is the moment the approver
								     is already deciding what the enrollment is for. Left
								     empty, notifications reach everyone holding the
								     account; a team alias reaches the people who
								     actually run the job. Editable later either way. -->
								<label class="flex max-w-[420px] flex-col gap-1">
									<span class="text-dense text-ink-muted">Notification address (optional)</span>
									<input
										type="email"
										bind:value={notificationEmail}
										data-testid="notification-email-input"
										placeholder="deploys@example.com"
										aria-describedby="notification-email-help"
										class="min-h-target rounded-md border border-border-control bg-surface px-3 py-2 text-dense text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
									/>
									<span id="notification-email-help" class="text-meta text-ink-muted">
										Where notifications about this enrollment go — redemptions, the expiry reminder,
										and any use of the code after it expires. Leave empty to notify everyone holding
										the account.
									</span>
								</label>
								{#if (pinEnabled || retrievalEnabled) && sourcePolicy}
									{#key detail.id}
										<SourceAddressTable
											pin={pinEnabled
												? {
														label: 'Pin',
														title: 'Certificate pin',
														description:
															'Written into every certificate this code produces as source-address. Target hosts refuse the certificate from anywhere else, so choose the addresses the job connects from: behind NAT, the ones reported by the client.',
														emptyText: 'none, certificates from this code work from any address',
														policy: sourcePolicy.pin,
														startsChecked: (c) => !c.observed || c.link !== undefined
													}
												: undefined}
											retrieval={retrievalEnabled
												? {
														label: 'Lock',
														title: 'Retrieval lock',
														description:
															"Where this code may be redeemed from. This server checks it against the address it sees, so choose the address it saw this request come from. A refused attempt is logged and the account's holders are told.",
														emptyText: 'none, this code can be redeemed from any address',
														policy: sourcePolicy.retrieval,
														startsChecked: (c) => c.observed
													}
												: undefined}
											{candidates}
											disabled={busy}
											bind:pinNetworks={sourceAddressPin}
											bind:retrievalNetworks
											bind:pinProblem
											bind:retrievalProblem
										/>
									{/key}
								{/if}
							</div>
						</div>
					{/if}
					{#if actionError}
						<Alert variant="error" title="Could not record your decision" testid="action-error">
							{actionError}
						</Alert>
					{/if}
					<div
						class="flex items-start gap-2 rounded-md bg-trimmed-surface px-3 py-2.5 text-dense text-ink"
						data-testid="approve-only-if"
					>
						<span class="mt-0.5 shrink-0 text-trimmed">
							<Icon name="alert-triangle" size="sm" />
						</span>
						<span class="flex flex-col gap-1">
							<span class="font-medium">{startedCheck}</span>
							<span class="text-ink-muted" data-testid="approve-addresses">
								The server received this request from
								<span class="font-mono text-ink">{detail.source_ip}</span>{#if viewerIP}, and sees
									you connecting from <span class="font-mono text-ink">{viewerIP}</span>.
									{#if sameAddress}They match.{:else}They differ, which is normal when your terminal
										is on another machine or network. If you can't account for it, deny the request.{/if}{:else}.{/if}
							</span>
						</span>
					</div>
					<!-- Deny first, Approve last: the affirming action sits where the
					     eye finishes, and the destructive one is not the button a
					     hurried hand lands on by default. -->
					<div class="flex flex-wrap items-center justify-end gap-2.5">
						<!-- "Approvable until" is advanced-only, except in its last
						     minute, when the time left sits beside the buttons it
						     is a deadline for. -->
						{#if simplified && secondsLeft !== null && secondsLeft > 0 && secondsLeft <= 60}
							<span
								class="mr-auto text-dense text-trimmed tabular-nums"
								role="timer"
								data-testid="approval-countdown"
							>
								Expires in {formatCountdown(secondsLeft)}
							</span>
						{/if}
						<Button testid="deny-button" variant="ghost" {busy} onclick={ondeny}>
							<Icon name="x" size="sm" />
							Deny
						</Button>
						{#if sourceProblem}
							<span class="mr-auto text-dense text-ink-muted" data-testid="approve-needs-source">
								{sourceProblem}
							</span>
						{:else if picksPrincipals && selectedPrincipals.length === 0}
							<!-- Beside the button it explains: the picker that
							     emptied it can be a screen away at the advanced level. -->
							<span class="mr-auto text-dense text-ink-muted" data-testid="approve-needs-principal">
								Select at least one account to approve.
							</span>
						{/if}
						<Button
							testid="approve-button"
							{busy}
							disabled={(isServiceRequest && !selectedServiceAccount) ||
								(picksPrincipals && selectedPrincipals.length === 0) ||
								!!sourceProblem}
							onclick={onapprove}
						>
							<Icon name="check" size="sm" />
							{busy ? 'Working…' : 'Approve'}
						</Button>
					</div>
				</div>
			{/if}
		</div>
	</div>

	<SimplifiedHint />

	<p class="text-center text-meta text-ink-muted">
		Approvals and denials are logged. Yours are in
		<a
			class="inline-flex min-h-target items-center text-accent hover:underline"
			href={resolve('logs/me')}
		>
			your history
		</a>.
	</p>
</div>
