<script lang="ts">
	import {
		RetrievalOutcomeRefusedSource,
		RetrievalOutcomeSignFailed
	} from '#lib/api/generated/enums.js';
	import type { EnrollmentRetrievalResponse } from '#lib/api/generated/webtypes.js';
	import { formatDateTime } from '#lib/format.js';
	import MonoChip from './MonoChip.svelte';
	import PageSection from './PageSection.svelte';

	// Every redemption of one code: when, from where, and whether a
	// certificate actually came out. Shared by both service-code pages, and
	// last on both — it is the one part of the page that grows without bound,
	// and the facts and controls above it are what a reader came for.
	//
	// It answers the question the summary rows above it used to only gesture
	// at. "Last redeemed, 12 redemptions" says a job is alive; which host
	// pulled the certificate, and whether any attempt failed, is what tells
	// an operator whether it is the job they think it is.
	interface Props {
		/** The most recent page of the log, newest first. */
		retrievals: EnrollmentRetrievalResponse[];
		/** Every logged redemption, not just the ones in `retrievals`. */
		total: number;
		/** The section's heading; the simplified page shows the latest few
		 *  under a heading that says so. */
		title?: string;
	}

	let { retrievals, total, title = 'Redemption history' }: Props = $props();

	// The server caps the log it returns, so the page has to say what it is
	// showing a slice of rather than let the last row read as the first
	// redemption.
	const truncated = $derived(retrievals.length < total);

	/** failureLabel names how a redemption failed, or null for one that
	 *  delivered a certificate. A row from before outcomes were recorded
	 *  has only succeeded to go on. */
	function failureLabel(retrieval: EnrollmentRetrievalResponse): string | null {
		if (retrieval.outcome === RetrievalOutcomeRefusedSource) {
			return 'Refused: outside the networks this code may be redeemed from';
		}
		if (retrieval.outcome === RetrievalOutcomeSignFailed || !retrieval.succeeded) {
			return 'Failed';
		}
		return null;
	}
</script>

<PageSection {title}>
	{#if retrievals.length === 0}
		<p class="text-dense text-ink-muted">Never redeemed.</p>
	{:else}
		{#if truncated}
			<!-- Said before the list, not after it: a reader who stops scrolling
			     partway through still needs to know this is the recent end of a
			     longer history, not all of it. -->
			<p class="mb-2 text-dense text-ink-muted">
				The {retrievals.length} most recent of {total} redemptions.
			</p>
		{/if}
		<dl class="divide-y divide-border-subtle">
			<!-- Keyed by position: reusable codes mean two redemptions can land
			     in the same second, and a keyed each throws on a duplicate key
			     rather than rendering it. -->
			{#each retrievals as retrieval, index (index)}
				<div class="flex items-center justify-between gap-3 py-3">
					<div>
						<div class="text-dense">{formatDateTime(retrieval.retrieved_at)}</div>
						<div class="mt-1 flex flex-wrap items-center gap-1.5">
							<MonoChip>{retrieval.source_ip}</MonoChip>
							{#if failureLabel(retrieval)}
								<span class="text-meta font-semibold text-danger" data-testid="redemption-failure">
									{failureLabel(retrieval)}
								</span>
							{/if}
						</div>
					</div>
					<!-- A refused redemption was never given a serial: no
					     certificate exists for it, so there is nothing to show. -->
					{#if retrieval.outcome !== RetrievalOutcomeRefusedSource}
						<span class="text-meta text-ink-muted">
							Serial <span class="font-mono">{retrieval.certificate_serial}</span>
						</span>
					{/if}
				</div>
			{/each}
		</dl>
	{/if}
</PageSection>
