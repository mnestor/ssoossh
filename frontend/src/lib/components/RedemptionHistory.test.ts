import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';

import type { EnrollmentRetrievalResponse } from '#lib/api/generated/webtypes.js';
import RedemptionHistory from './RedemptionHistory.svelte';

/** row builds one redemption that delivered a certificate. */
function row(overrides: Partial<EnrollmentRetrievalResponse> = {}): EnrollmentRetrievalResponse {
	return {
		retrieved_at: '2026-11-30T09:00:00Z',
		source_ip: '203.0.113.9',
		certificate_serial: '7346115228134082560',
		succeeded: true,
		outcome: 'succeeded',
		...overrides
	};
}

describe('RedemptionHistory', () => {
	it('should say a refused redemption came from outside the allowed networks', () => {
		render(RedemptionHistory, {
			retrievals: [row({ succeeded: false, outcome: 'refused_source', certificate_serial: '0' })],
			total: 1
		});
		expect(screen.getByTestId('redemption-failure')).toHaveTextContent(
			'Refused: outside the networks'
		);
	});

	it('should show no serial for a refused redemption', () => {
		render(RedemptionHistory, {
			retrievals: [row({ succeeded: false, outcome: 'refused_source', certificate_serial: '0' })],
			total: 1
		});
		expect(screen.queryByText(/Serial/)).not.toBeInTheDocument();
	});

	it('should call a signing failure failed', () => {
		render(RedemptionHistory, {
			retrievals: [row({ succeeded: false, outcome: 'sign_failed' })],
			total: 1
		});
		expect(screen.getByTestId('redemption-failure')).toHaveTextContent('Failed');
	});

	it('should call an older failed row failed when it has no outcome', () => {
		render(RedemptionHistory, {
			retrievals: [row({ succeeded: false, outcome: undefined })],
			total: 1
		});
		expect(screen.getByTestId('redemption-failure')).toHaveTextContent('Failed');
	});

	it('should mark nothing on a delivered redemption', () => {
		render(RedemptionHistory, { retrievals: [row()], total: 1 });
		expect(screen.queryByTestId('redemption-failure')).not.toBeInTheDocument();
	});
});
