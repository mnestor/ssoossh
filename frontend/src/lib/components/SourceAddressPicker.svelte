<script lang="ts">
	import type { SourceAddressAxisResponse } from '#lib/api/generated/webtypes.js';
	import {
		addressCount,
		checkNetwork,
		collapseNetworks,
		defaultNetwork,
		type PickerRow,
		type SourceCandidate
	} from '#lib/sourceAddress.js';
	import MonoChip from './MonoChip.svelte';
	import SectionLabel from './SectionLabel.svelte';

	// One source-address axis on a service approval: every address the
	// request carried as a row, each with a checkbox and a network the
	// approver may widen it to. Used twice, for the certificate pin and for
	// the retrieval lock, which take the same shape and differ in what the
	// result means and in which rows start checked.
	//
	// The server re-checks every value on approve; the checks here only say
	// why it would refuse before the press (DESIGN.md, Forms).
	interface Props {
		/** Which axis, for test ids and field ids. */
		axis: 'pin' | 'retrieval';
		title: string;
		/** One sentence: what the result does and who enforces it. */
		description: string;
		/** What an empty selection means, said instead of a result. */
		emptyText: string;
		policy: SourceAddressAxisResponse;
		candidates: SourceCandidate[];
		/** Which rows start checked. */
		startsChecked: (candidate: SourceCandidate) => boolean;
		disabled?: boolean;
		/** The collapsed networks the approval will send. */
		networks?: string[];
		/** Why Approve must wait, or null when this axis is ready. */
		problem?: string | null;
	}

	let {
		axis,
		title,
		description,
		emptyText,
		policy,
		candidates,
		startsChecked,
		disabled = false,
		networks = $bindable([]),
		problem = $bindable(null)
	}: Props = $props();

	// Seeded once from the candidates. The approval page keys this
	// component on the request, so a different request starts afresh and
	// the approver's edits are never overwritten by a re-render.
	// svelte-ignore state_referenced_locally
	let rows = $state<PickerRow[]>(
		candidates.map((candidate) => ({
			address: candidate.address,
			checked: startsChecked(candidate),
			value: defaultNetwork(candidate, policy)
		}))
	);

	/** errorFor is why the server would refuse a checked row, or null. */
	function errorFor(row: PickerRow): string | null {
		return row.checked ? checkNetwork(row.value, row.address, policy) : null;
	}

	const errors = $derived(rows.map(errorFor));
	const anyChecked = $derived(rows.some((row) => row.checked));
	const collapsed = $derived(
		collapseNetworks(rows.filter((row, i) => row.checked && errors[i] === null).map((r) => r.value))
	);
	const required = $derived(policy.mode === 'required');
	const tooMany = $derived(collapsed.length > policy.max_entries);

	// Pushed to the parent, which sends networks and holds Approve on
	// problem. Ordered by what the approver fixes first.
	$effect(() => {
		networks = collapsed;
		if (errors.some((e) => e !== null)) {
			problem = `Fix the ${title.toLowerCase()} network marked above.`;
		} else if (required && !anyChecked) {
			problem = `Choose at least one network for the ${title.toLowerCase()}.`;
		} else if (tooMany) {
			problem = `The ${title.toLowerCase()} allows at most ${policy.max_entries} networks.`;
		} else {
			problem = null;
		}
	});

	const fieldId = (index: number) => `source-${axis}-${index}`;
</script>

<div class="mt-3" data-testid="source-{axis}">
	<SectionLabel>{title}</SectionLabel>
	<p class="mb-2 max-w-[70ch] text-dense text-ink-muted">{description}</p>

	<div class="divide-y divide-border-subtle" role="group" aria-label={title}>
		{#each rows as row, index (row.address)}
			{@const candidate = candidates[index]}
			{@const error = errors[index]}
			<div class="flex flex-col gap-1.5 py-2 sm:flex-row sm:items-start sm:gap-3">
				<label class="flex min-h-target items-center gap-2 text-sm text-ink sm:w-80 sm:shrink-0">
					<input
						type="checkbox"
						class="accent-ink"
						bind:checked={row.checked}
						{disabled}
						data-testid="source-{axis}-check-{index}"
					/>
					<span class="font-mono text-dense break-all">{row.address}</span>
					<span class="text-dense text-ink-muted">
						{!candidate.observed
							? 'reported by the client'
							: candidate.link
								? 'reported by the client and seen by this server'
								: 'seen by this server'}
					</span>
				</label>
				{#if row.checked}
					<div class="flex w-full max-w-[420px] flex-col gap-1">
						<input
							id={fieldId(index)}
							type="text"
							bind:value={row.value}
							{disabled}
							spellcheck="false"
							autocomplete="off"
							aria-label="Network for {row.address}"
							aria-invalid={error !== null}
							aria-describedby="{fieldId(index)}-note"
							data-testid="source-{axis}-value-{index}"
							class="min-h-target rounded-md border border-border-control bg-surface px-3 py-2 font-mono text-dense text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
						/>
						<span
							id="{fieldId(index)}-note"
							class="text-meta"
							class:text-danger={error !== null}
							class:text-ink-muted={error === null}
							data-testid="source-{axis}-note-{index}"
						>
							{error ?? addressCount(row.value)}
						</span>
					</div>
				{/if}
			</div>
		{/each}
	</div>

	<div
		class="mt-2 flex flex-wrap items-center gap-1.5 text-dense"
		data-testid="source-{axis}-result"
	>
		{#if !anyChecked}
			<span class="text-ink-muted">{emptyText}</span>
		{:else if collapsed.length > 0}
			<span class="text-ink-muted">Result:</span>
			{#each collapsed as network (network)}
				<MonoChip>{network}</MonoChip>
			{/each}
		{/if}
	</div>
</div>
