import { render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The approval page at the simplified detail level: which sections a person
// still sees there, and the critical options and trimmed extensions that
// must stay visible. Split from page.test.ts, which covers the advanced
// level and the decision flow; the route stubs below are the same.
const { pageState, redirectIfUnauthenticated } = vi.hoisted(() => ({
	pageState: { params: { id: 'req-1' } },
	redirectIfUnauthenticated: vi.fn()
}));

vi.mock('$app/state', () => ({ page: pageState }));
vi.mock('#lib/auth.js', async () => {
	const actual = await vi.importActual<typeof import('#lib/auth.js')>('#lib/auth.js');
	return { ...actual, redirectIfUnauthenticated };
});

import { detail } from '#lib/detail.svelte.js';

import Page from './+page.svelte';

/** mockFetch stubs the global fetch with one enveloped response. */
function mockFetch(status: number, body: object = {}) {
	vi.stubGlobal(
		'fetch',
		vi.fn(() =>
			Promise.resolve(
				new Response(JSON.stringify({ data: body, error: status === 200 ? null : 'denied' }), {
					status,
					headers: { 'Content-Type': 'application/json' }
				})
			)
		)
	);
}

beforeEach(() => {
	redirectIfUnauthenticated.mockReset();
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe('at the simplified detail level', () => {
	/** pamRequest is a pending sudo request, overridable per case. */
	function pamRequest(overrides: Record<string, unknown> = {}) {
		return {
			id: 'req-pam',
			type: 'pam',
			status: 'pending',
			source_ip: '10.0.0.5',
			public_key: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5',
			principals: [],
			valid_seconds: 30,
			requested: { extensions: [], no_touch_required: false },
			granted: { extensions: [], no_touch_required: false },
			created_at: '2026-08-14T09:00:00Z',
			expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
			approval_url: '/approve/req-pam',
			is_owned_by_you: true,
			already_closed: false,
			target_account: 'root',
			hostname: 'web01',
			process: 'systemctl restart nginx',
			pam_service: 'sudo',
			tty: 'pts/3',
			client: 'pam_ssoossh-c/0.3.0',
			caller_pid: 4242,
			...overrides
		};
	}

	/** renderSimplified opens a request at the simplified level. */
	async function renderSimplified(overrides: Record<string, unknown> = {}) {
		vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => undefined });
		detail.level = 'simplified';
		mockFetch(200, pamRequest(overrides));
		redirectIfUnauthenticated.mockReturnValue(false);
		render(Page);
		await screen.findByTestId('approval-view');
	}

	afterEach(() => {
		detail.level = 'advanced';
	});

	it('should open with who asked', async () => {
		await renderSimplified();
		expect(screen.getByTestId('request-line')).toHaveTextContent('root');
	});

	// The address the server saw is not a claim, so it is not filed under the
	// tiles' "never verified" caption; it sits with the check by the buttons.
	it('should keep the server-observed address out of the claimed tiles', async () => {
		await renderSimplified();
		expect(screen.getByTestId('request-line')).not.toHaveTextContent('10.0.0.5');
	});

	it('should show the server-observed address beside the buttons', async () => {
		await renderSimplified();
		expect(screen.getByTestId('approve-addresses')).toHaveTextContent('10.0.0.5');
	});

	it('should say what the request runs', async () => {
		await renderSimplified();
		expect(screen.getByTestId('request-line')).toHaveTextContent('systemctl restart nginx');
	});

	it('should say which machine it is on', async () => {
		await renderSimplified();
		expect(screen.getByTestId('request-line')).toHaveTextContent('web01');
	});

	it('should drop the request id', async () => {
		await renderSimplified();
		expect(screen.queryByTestId('request-id')).not.toBeInTheDocument();
	});

	// R1: the claimed service stays.
	it('should keep the claimed service', async () => {
		await renderSimplified();
		expect(screen.getByText('sudo')).toBeInTheDocument();
	});

	it('should drop the process ids', async () => {
		await renderSimplified();
		expect(screen.queryByText(/pid 4242/)).not.toBeInTheDocument();
	});

	it('should drop the reporting client', async () => {
		await renderSimplified();
		expect(screen.queryByText('pam_ssoossh-c/0.3.0')).not.toBeInTheDocument();
	});

	it('should keep the decision itself', async () => {
		await renderSimplified();
		expect(screen.getByTestId('approve-button')).toBeInTheDocument();
	});

	it('should not count down while more than a minute is left', async () => {
		await renderSimplified();
		expect(screen.queryByTestId('approval-countdown')).not.toBeInTheDocument();
	});

	// "Approvable until" is advanced-only except in its last minute.
	it('should count down beside the buttons in the last minute', async () => {
		await renderSimplified({ expires_at: new Date(Date.now() + 40 * 1000).toISOString() });
		expect(screen.getByTestId('approval-countdown')).toHaveTextContent(/Expires in 0:\d\d/);
	});

	it('should give an expired request its own notice', async () => {
		await renderSimplified({ status: 'expired', already_closed: true });
		expect(screen.getByTestId('expired-notice')).toHaveTextContent('Run the client again');
	});

	// R3: who decided is history; the certificate page keeps it.
	it('should drop the decision record', async () => {
		await renderSimplified({
			status: 'approved',
			already_closed: true,
			decided_at: '2026-08-14T09:01:00Z',
			decided_by_outcome: 'approved',
			decided_by_username: 'alice'
		});
		expect(screen.queryByText('Decision record')).not.toBeInTheDocument();
	});

	// R3: the pam-headless note is never hidden.
	it('should keep the note that a request looks unattended', async () => {
		await renderSimplified({ tty: undefined });
		expect(screen.getByTestId('pam-headless-note')).toBeInTheDocument();
	});

	it('should say what it left out', async () => {
		await renderSimplified();
		expect(screen.getByTestId('detail-hint')).toBeInTheDocument();
	});
});

// A trimmed critical option, or a granted force-command, changes what the
// certificate does, so the simplified page shows the Critical options list
// for either, and drops it otherwise.
describe('critical options at the simplified level', () => {
	/** renderCritical opens a request of the given type (user by default) at
	 * the simplified level with the given requested and granted critical
	 * options. */
	async function renderCritical(
		requested: Record<string, unknown>,
		granted: Record<string, unknown>,
		type: 'user' | 'service' = 'user'
	) {
		vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => undefined });
		detail.level = 'simplified';
		mockFetch(200, {
			id: 'req-1',
			type,
			status: 'pending',
			source_ip: '198.51.100.7',
			public_key: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5',
			principals: [],
			valid_seconds: 28800,
			requested: { extensions: [], no_touch_required: false, ...requested },
			granted: { extensions: [], no_touch_required: false, ...granted },
			created_at: '2026-08-14T09:00:00Z',
			approval_url: '/approve/req-1',
			is_owned_by_you: true,
			already_closed: false
		});
		redirectIfUnauthenticated.mockReturnValue(false);
		render(Page);
		await screen.findByTestId('approval-view');
	}

	/** One requested force-command trimmed, one no-touch-required granted. */
	const narrowed = (): Promise<void> =>
		renderCritical(
			{ force_command: 'backup.sh', no_touch_required: true },
			{ no_touch_required: true }
		);

	afterEach(() => {
		detail.level = 'advanced';
	});

	it('should show the Critical options section when one is trimmed', async () => {
		await narrowed();
		expect(screen.getByText('Critical options')).toBeInTheDocument();
	});

	it('should list the trimmed critical option struck through', async () => {
		await narrowed();
		expect(screen.getByTestId('option-trimmed')).toHaveTextContent('force-command: backup.sh');
	});

	it('should list the granted critical option beside it', async () => {
		await narrowed();
		expect(screen.getByTestId('option-granted')).toHaveTextContent('no-touch-required');
	});

	it('should warn that less than was requested', async () => {
		await narrowed();
		expect(screen.getByTestId('narrowed-warning')).toBeInTheDocument();
	});

	it('should drop the Critical options section when nothing is trimmed', async () => {
		await renderCritical({ no_touch_required: true }, { no_touch_required: true });
		expect(screen.queryByText('Critical options')).not.toBeInTheDocument();
	});

	// The command is what the certificate will run, whatever the client asks
	// for: the approver is approving it, so it shows at every level.
	it('should show the Critical options section when a force-command is granted', async () => {
		await renderCritical({ force_command: 'backup.sh' }, { force_command: 'backup.sh' }, 'service');
		expect(screen.getByText('Critical options')).toBeInTheDocument();
	});

	it('should list the granted force-command with its value', async () => {
		await renderCritical({ force_command: 'backup.sh' }, { force_command: 'backup.sh' }, 'service');
		expect(screen.getByTestId('option-granted')).toHaveTextContent('force-command: backup.sh');
	});

	it('should not warn that less was requested when the force-command is granted', async () => {
		await renderCritical({ force_command: 'backup.sh' }, { force_command: 'backup.sh' }, 'service');
		expect(screen.queryByTestId('narrowed-warning')).not.toBeInTheDocument();
	});

	// The requested source_addresses is the client's own interfaces plus the
	// observed address, sent on every request; it is not a request for the
	// option and must not read as one the server removed.
	it('should not strike through a source-address nobody asked for', async () => {
		await renderCritical({ source_addresses: ['192.0.2.10', '198.51.100.7'] }, {});
		expect(screen.queryByTestId('option-trimmed')).not.toBeInTheDocument();
	});

	it('should not warn that less was requested over the reported addresses', async () => {
		await renderCritical({ source_addresses: ['192.0.2.10', '198.51.100.7'] }, {});
		expect(screen.queryByTestId('narrowed-warning')).not.toBeInTheDocument();
	});
});

// Options the config does not allow are shown struck through before
// approval at both levels (SSOOSSH.md), so the simplified page lists a
// trimmed extension and carries the narrowed warning too.
describe('a trimmed extension at the simplified level', () => {
	/** renderNarrowed opens a user request whose permit-port-forwarding
	 * the server trimmed, at the simplified level. */
	async function renderNarrowed() {
		vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => undefined });
		detail.level = 'simplified';
		mockFetch(200, {
			id: 'req-1',
			type: 'user',
			status: 'pending',
			source_ip: '198.51.100.7',
			public_key: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5',
			principals: [],
			valid_seconds: 28800,
			requested: {
				extensions: ['permit-pty', 'permit-port-forwarding'],
				no_touch_required: false
			},
			granted: { extensions: ['permit-pty'], no_touch_required: false },
			created_at: '2026-08-14T09:00:00Z',
			approval_url: '/approve/req-1',
			is_owned_by_you: true,
			already_closed: false
		});
		redirectIfUnauthenticated.mockReturnValue(false);
		render(Page);
		await screen.findByTestId('approval-view');
	}

	afterEach(() => {
		detail.level = 'advanced';
	});

	it('should list the trimmed extension struck through', async () => {
		await renderNarrowed();
		expect(screen.getByTestId('option-trimmed')).toHaveTextContent('permit-port-forwarding');
	});

	it('should still list the granted extension', async () => {
		await renderNarrowed();
		expect(screen.getByTestId('option-granted')).toHaveTextContent('permit-pty');
	});

	it('should label the trimmed extension as not permitted', async () => {
		await renderNarrowed();
		expect(screen.getByText('not permitted by this server')).toBeInTheDocument();
	});

	it('should warn that less than was requested', async () => {
		await renderNarrowed();
		expect(screen.getByTestId('narrowed-warning')).toBeInTheDocument();
	});
});
