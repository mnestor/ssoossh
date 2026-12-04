<script lang="ts" module>
	import type { SourceAddressAxisResponse } from '#lib/api/generated/webtypes.js';
	import type { SourceCandidate } from '#lib/sourceAddress.js';

	/** One source-address axis as a column of the table. */
	export interface SourceAddressColumn {
		/** The column head, one word: "Pin" or "Lock". */
		label: string;
		/** The axis's full name, used in the reasons Approve is held. */
		title: string;
		/** One sentence: what the column does and who enforces it. */
		description: string;
		/** What an empty column means, said after the label in the summary. */
		emptyText: string;
		policy: SourceAddressAxisResponse;
		/** Which addresses start checked. */
		startsChecked: (candidate: SourceCandidate) => boolean;
	}
</script>

<script lang="ts">
	import {
		addressCount,
		axisRows,
		checkNetwork,
		collapseNetworks,
		covers,
		parseNetwork,
		sharedPrefix,
		sourceRows,
		type AxisRow,
		type SourceRow
	} from '#lib/sourceAddress.js';
	import Icon from './Icon.svelte';
	import MonoChip from './MonoChip.svelte';
	import SectionLabel from './SectionLabel.svelte';

	// Both source-address axes of a service approval in one table: a row per
	// address the request carried, grouped under the link it was reported
	// on, with a checkbox column for the certificate pin and one for the
	// retrieval lock. The two axes take the same addresses, so one list
	// replaces two. Each checked address is sent as its own network (the
	// host, unless default_prefix says otherwise); a row group can instead
	// send its whole subnet, which a host that rotates IPv6 privacy
	// addresses needs.
	//
	// The server re-checks every value on approve; the checks here only say
	// why it would refuse before the press (DESIGN.md, Forms).
	interface Props {
		/** The certificate pin column, or undefined when the axis is disabled. */
		pin?: SourceAddressColumn;
		/** The retrieval lock column, or undefined when the axis is disabled. */
		retrieval?: SourceAddressColumn;
		candidates: SourceCandidate[];
		disabled?: boolean;
		/** The collapsed networks each axis will send. */
		pinNetworks?: string[];
		retrievalNetworks?: string[];
		/** Why Approve must wait for an axis, or null when it is ready. */
		pinProblem?: string | null;
		retrievalProblem?: string | null;
	}

	let {
		pin,
		retrieval,
		candidates,
		disabled = false,
		pinNetworks = $bindable([]),
		retrievalNetworks = $bindable([]),
		pinProblem = $bindable(null),
		retrievalProblem = $bindable(null)
	}: Props = $props();

	type Axis = 'pin' | 'retrieval';

	/** A long row group shows this many addresses until asked for the rest. */
	const shownBeforeMore = 3;

	// Seeded once from the candidates. The approval page keys this
	// component on the request, so a different request starts afresh and
	// the approver's edits are never overwritten by a re-render.
	// svelte-ignore state_referenced_locally
	const rows: SourceRow[] = sourceRows(candidates);
	// svelte-ignore state_referenced_locally
	const columns: { axis: Axis; column: SourceAddressColumn }[] = [
		...(pin ? [{ axis: 'pin' as const, column: pin }] : []),
		...(retrieval ? [{ axis: 'retrieval' as const, column: retrieval }] : [])
	];
	let cells = $state<Record<Axis, AxisRow[]>>({
		// svelte-ignore state_referenced_locally
		pin: pin ? axisRows(rows, pin.policy, pin.startsChecked) : [],
		// svelte-ignore state_referenced_locally
		retrieval: retrieval ? axisRows(rows, retrieval.policy, retrieval.startsChecked) : []
	});
	let expanded = $state<boolean[]>(rows.map(() => false));

	/** widerThanHost reports whether a network covers more than one address. */
	function widerThanHost(value: string): boolean {
		const net = parseNetwork(value);
		return net !== null && net.bits < (net.family === 4 ? 32 : 128);
	}

	/**
	 * canWiden reports whether an axis's subnet for a row is worth offering:
	 * wider than the hosts' own networks, and wider than one host. With the
	 * ceiling at a single host the subnet is only the first address, which
	 * the row's checkboxes already offer.
	 */
	const canWiden = (cell: AxisRow) =>
		cell.values.some((v) => v !== cell.value) && widerThanHost(cell.value);

	/** rotates reports whether a row group holds an address that rotates. */
	const rotates = (row: SourceRow) => row.members.some((m) => m.temporary);

	/**
	 * offersSubnet reports whether any column's subnet for a row covers more
	 * than one host, so pointing to it can help.
	 */
	const offersSubnet = (r: number) =>
		columns.some(({ axis }) => widerThanHost(cells[axis][r].value));

	/** wholeError is why the server would refuse an axis's subnet for a row, or null. */
	function wholeError(axis: Axis, column: SourceAddressColumn, r: number): string | null {
		const cell = cells[axis][r];
		return cell.whole
			? checkNetwork(
					cell.value,
					rows[r].members.map((m) => m.address),
					column.policy
				)
			: null;
	}

	/** memberError is why the server would refuse a checked address's network, or null. */
	function memberError(
		axis: Axis,
		column: SourceAddressColumn,
		r: number,
		m: number
	): string | null {
		const cell = cells[axis][r];
		return !cell.whole && cell.checked[m]
			? checkNetwork(cell.values[m], rows[r].members[m].address, column.policy)
			: null;
	}

	/** coverage says how many of a row's addresses an axis's subnet holds. */
	function coverage(cell: AxisRow, row: SourceRow): string {
		const covered = row.members.filter((m) => covers(cell.value, m.address)).length;
		return covered === row.members.length
			? `covers all ${covered}`
			: `covers ${covered} of ${row.members.length}`;
	}

	/** visible lists a row group's members to show: all, or the first few and the observed. */
	function visible(r: number): number[] {
		const all = rows[r].members.map((_, m) => m);
		if (expanded[r] || all.length <= shownBeforeMore + 1) {
			return all;
		}
		return all.filter((m) => m < shownBeforeMore || rows[r].members[m].observed);
	}

	/** Everything one axis derives from its settings, for the summary and the parent. */
	interface AxisResult {
		networks: string[];
		wholeErrors: (string | null)[];
		memberErrors: (string | null)[][];
		problem: string | null;
	}

	function resultFor(axis: Axis, column: SourceAddressColumn): AxisResult {
		const axisCells = cells[axis];
		const wholeErrors = rows.map((_, r) => wholeError(axis, column, r));
		const memberErrors = rows.map((row, r) =>
			row.members.map((_, m) => memberError(axis, column, r, m))
		);
		const networks = collapseNetworks(
			axisCells.flatMap((cell, r) =>
				cell.whole
					? wholeErrors[r] === null
						? [cell.value]
						: []
					: cell.values.filter((_, m) => cell.checked[m] && memberErrors[r][m] === null)
			)
		);
		const anyChecked = axisCells.some((cell) => cell.whole || cell.checked.some(Boolean));
		const name = column.title.toLowerCase();
		let problem: string | null = null;
		if (wholeErrors.some((e) => e !== null) || memberErrors.flat().some((e) => e !== null)) {
			problem = `Fix the ${name} network marked above.`;
		} else if (column.policy.mode === 'required' && !anyChecked) {
			problem = `Choose at least one network for the ${name}.`;
		} else if (networks.length > column.policy.max_entries) {
			problem = `The ${name} allows at most ${column.policy.max_entries} networks.`;
		}
		return { networks, wholeErrors, memberErrors, problem };
	}

	const results = $derived({
		pin: pin ? resultFor('pin', pin) : null,
		retrieval: retrieval ? resultFor('retrieval', retrieval) : null
	});

	// Pushed to the parent, which sends networks and holds Approve on problem.
	$effect(() => {
		pinNetworks = results.pin?.networks ?? [];
		pinProblem = results.pin?.problem ?? null;
		retrievalNetworks = results.retrieval?.networks ?? [];
		retrievalProblem = results.retrieval?.problem ?? null;
	});

	const fieldId = (axis: Axis, r: number) => `source-${axis}-${r}`;
</script>

<!-- Text with a break allowed after each colon only: IPv6 wraps between
     hextets, never inside one. -->
{#snippet hextets(text: string)}{#each text.split(':') as part, i (i)}{#if i > 0}:<wbr
			/>{/if}{part}{/each}{/snippet}

<!-- An address with the part its link shares dimmed, leaving the part that
     tells hosts apart. -->
{#snippet address(text: string, prefix: string, r: number, m: number)}
	<span class="font-mono text-dense" data-testid="source-address-{r}-{m}">
		{#if prefix}<span class="text-ink-muted" data-testid="source-prefix-{r}-{m}">
				{@render hextets(prefix)}
			</span>{/if}{@render hextets(text.slice(prefix.length))}
	</span>
{/snippet}

<div class="mt-3" data-testid="source-addresses">
	<SectionLabel>Source addresses</SectionLabel>
	<div class="mb-2 flex max-w-[70ch] flex-col gap-1 text-dense text-ink-muted">
		{#each columns as { column } (column.label)}
			<p><span class="font-semibold text-ink">{column.label}.</span> {column.description}</p>
		{/each}
	</div>

	<table class="data-table">
		<thead>
			<tr>
				<th scope="col">Address</th>
				{#each columns as { axis, column } (axis)}
					<th scope="col" class="w-16 text-center" data-testid="source-{axis}">{column.label}</th>
				{/each}
			</tr>
		</thead>
		{#each rows as row, r (row.key)}
			{@const prefix = sharedPrefix(row)}
			<tbody class="border-b border-border-subtle last:border-b-0" data-testid="source-group-{r}">
				{#if !row.lone}
					<tr>
						<th scope="rowgroup" class="px-3 pt-2 pb-1 text-left font-normal">
							<span class="font-mono text-dense text-ink-muted" data-testid="source-subnet-{r}">
								{@render hextets(row.key)}
							</span>
							<span class="ml-2 text-meta whitespace-nowrap text-ink-muted">whole subnet</span>
						</th>
						{#each columns as { axis, column } (axis)}
							{@const cell = cells[axis][r]}
							<td class="border-b-0 px-3 pt-2 pb-1 text-center">
								{#if canWiden(cell)}
									<label class="inline-flex min-h-target min-w-target items-center justify-center">
										<input
											type="checkbox"
											class="accent-ink"
											bind:checked={cell.whole}
											{disabled}
											aria-label="{column.label} the whole {row.key}"
											data-testid="source-{axis}-whole-{r}"
										/>
									</label>
								{/if}
							</td>
						{/each}
					</tr>
					<!-- A privacy host connects from its rotating addresses, so a
					     host network on one stops matching within a day; the
					     subnet is the fix when config allows one. -->
					{#if rotates(row)}
						<tr>
							<td colspan={columns.length + 1} class="border-b-0 px-3 pb-1">
								<p
									class="flex max-w-[70ch] items-start gap-1.5 text-meta text-trimmed"
									data-testid="source-rotating-note-{r}"
								>
									<span class="mt-0.5 inline-flex shrink-0">
										<Icon name="alert-triangle" size="xs" />
									</span>
									<span>
										Rotating addresses change within a day, and this host connects from them, so a
										pin or lock on one stops matching.
										{#if offersSubnet(r)}Use the whole subnet instead.{/if}
									</span>
								</p>
							</td>
						</tr>
					{/if}
					{#each columns as { axis, column } (axis)}
						{@const cell = cells[axis][r]}
						{@const error = results[axis]?.wholeErrors[r] ?? null}
						{#if cell.whole}
							<tr>
								<td colspan={columns.length + 1} class="border-b-0 px-3 py-1">
									<div class="flex flex-wrap items-center gap-x-3 gap-y-1">
										<label for={fieldId(axis, r)} class="text-dense text-ink">
											{column.label} subnet
										</label>
										<input
											id={fieldId(axis, r)}
											type="text"
											bind:value={cell.value}
											{disabled}
											spellcheck="false"
											autocomplete="off"
											aria-invalid={error !== null}
											aria-describedby="{fieldId(axis, r)}-note"
											data-testid="source-{axis}-value-{r}"
											class="min-h-target w-full max-w-[320px] rounded-md border border-border-control bg-surface px-3 py-2 font-mono text-dense text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
										/>
										<span
											id="{fieldId(axis, r)}-note"
											class="text-meta"
											class:text-danger={error !== null}
											class:text-ink-muted={error === null}
											data-testid="source-{axis}-note-{r}"
										>
											{error ?? `${addressCount(cell.value)}, ${coverage(cell, row)}`}
										</span>
									</div>
								</td>
							</tr>
						{/if}
					{/each}
				{/if}
				{#each visible(r) as m (m)}
					{@const member = row.members[m]}
					{@const notes = columns
						.map(({ axis, column }) => ({
							axis,
							column,
							error: results[axis]?.memberErrors[r][m] ?? null
						}))
						.filter((n) => n.error !== null)}
					<tr>
						<td class="border-b-0 py-1 {row.lone ? 'pt-2' : 'pl-6'}">
							<div class="flex flex-wrap items-baseline gap-x-2">
								{@render address(member.address, prefix, r, m)}
								{#if member.observed}
									<span
										class="inline-flex items-center rounded bg-surface-muted px-2 py-0.5 text-xs font-semibold text-ink-muted"
										data-testid="source-seen-{r}-{m}"
									>
										seen by this server
									</span>
								{/if}
								{#if member.temporary}
									<span
										class="inline-flex items-center rounded bg-trimmed-surface px-2 py-0.5 text-xs font-semibold text-trimmed"
										data-testid="source-rotating-{r}-{m}"
									>
										rotating
									</span>
								{/if}
							</div>
							{#each notes as note (note.axis)}
								<span
									id="{fieldId(note.axis, r)}-{m}-note"
									class="block text-meta text-danger"
									data-testid="source-{note.axis}-note-{r}-{m}"
								>
									{note.column.label}: {note.error}
								</span>
							{/each}
						</td>
						{#each columns as { axis, column } (axis)}
							{@const cell = cells[axis][r]}
							<td class="border-b-0 px-3 py-1 text-center">
								{#if cell.whole}
									{#if covers(cell.value, member.address)}
										<span class="inline-flex text-ink-muted">
											<Icon name="check" size="xs" /><span class="sr-only">
												covered by the {column.label.toLowerCase()} subnet
											</span>
										</span>
									{:else}
										<span
											class="inline-flex text-ink-muted"
											data-testid="source-{axis}-uncovered-{r}-{m}"
										>
											<Icon name="minus" size="xs" /><span class="sr-only">not covered</span>
										</span>
									{/if}
								{:else}
									<label class="inline-flex min-h-target min-w-target items-center justify-center">
										<input
											type="checkbox"
											class="accent-ink"
											bind:checked={cell.checked[m]}
											{disabled}
											aria-label="{column.label} {member.address}"
											aria-describedby={notes.some((n) => n.axis === axis)
												? `${fieldId(axis, r)}-${m}-note`
												: undefined}
											data-testid="source-{axis}-check-{r}-{m}"
										/>
									</label>
								{/if}
							</td>
						{/each}
					</tr>
				{/each}
				{#if visible(r).length < row.members.length}
					<tr>
						<td colspan={columns.length + 1} class="border-b-0 py-1 pl-6">
							<button
								type="button"
								class="min-h-target text-dense text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
								onclick={() => (expanded[r] = true)}
								data-testid="source-more-{r}"
							>
								Show {row.members.length - visible(r).length} more
							</button>
						</td>
					</tr>
				{/if}
			</tbody>
		{/each}
	</table>

	<div class="mt-2 flex flex-col gap-1 text-dense">
		{#each columns as { axis, column } (axis)}
			{@const result = results[axis]}
			{@const count = result?.networks.length ?? 0}
			<div data-testid="source-{axis}-result">
				{#if count === 0}
					<span class="text-ink-muted">{column.label}: {column.emptyText}</span>
				{:else}
					<details>
						<summary
							class="flex min-h-target w-fit cursor-pointer list-none items-center gap-1 text-ink-muted hover:text-ink [&::-webkit-details-marker]:hidden"
						>
							<Icon name="chevron-right" size="xs" />
							{column.label}: {count}
							{count === 1 ? 'network' : 'networks'}
							{#if count > column.policy.max_entries}
								<span class="text-danger">(at most {column.policy.max_entries})</span>
							{/if}
						</summary>
						<div class="flex flex-wrap gap-1.5 pb-1 pl-5">
							{#each result?.networks ?? [] as network (network)}
								<MonoChip>{network}</MonoChip>
							{/each}
						</div>
					</details>
				{/if}
			</div>
		{/each}
	</div>
</div>
