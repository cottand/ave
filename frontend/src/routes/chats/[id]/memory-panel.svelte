<script lang="ts">
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';
	import { del, getJSON, postJSON, putJSON, type Memory } from '#lib/api.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';

	let { chatId }: { chatId: string } = $props();

	let memories = $state<Memory[] | null>(null);
	let error = $state('');
	// editing is the memory being edited, or a new one of a kind.
	let editing = $state<{ id?: string; kind: Memory['kind']; title: string; content: string } | null>(null);
	let busy = $state(false);

	const facts = $derived(memories?.filter((m) => m.kind === 'fact') ?? []);
	const skills = $derived(memories?.filter((m) => m.kind === 'skill') ?? []);

	async function load() {
		try {
			memories = await getJSON<Memory[]>(fetch, `/api/chats/${chatId}/memory`);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}

	$effect(() => {
		load();
	});

	async function save() {
		if (!editing) return;
		busy = true;
		error = '';
		try {
			const body = { kind: editing.kind, title: editing.title, content: editing.content };
			if (editing.id) {
				await putJSON(`/api/chats/${chatId}/memory/${editing.id}`, body);
			} else {
				await postJSON(`/api/chats/${chatId}/memory`, body);
			}
			editing = null;
			await load();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = false;
		}
	}

	async function remove(memory: Memory) {
		error = '';
		try {
			await del(`/api/chats/${chatId}/memory/${memory.id}`, undefined);
			await load();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
</script>

{#snippet editor()}
	{#if editing}
		<div class="border-border flex flex-col gap-2 rounded-lg border p-3">
			{#if editing.kind === 'skill'}
				<Input bind:value={editing.title} placeholder="Skill title, e.g. Writing the weekly report" aria-label="Title" />
			{/if}
			<Textarea
				bind:value={editing.content}
				rows={editing.kind === 'skill' ? 8 : 2}
				placeholder={editing.kind === 'skill' ? 'How to do it, step by step' : 'e.g. Lives in Madrid; prefers metric units'}
				aria-label="Content"
			/>
			<div class="flex justify-end gap-2">
				<Button size="sm" variant="ghost" onclick={() => (editing = null)}>Cancel</Button>
				<Button size="sm" disabled={busy || !editing.content.trim() || (editing.kind === 'skill' && !editing.title.trim())} onclick={save}>
					Save
				</Button>
			</div>
		</div>
	{/if}
{/snippet}

{#snippet list(items: Memory[], kind: Memory['kind'])}
	<ul class="flex flex-col gap-1.5">
		{#each items as memory (memory.id)}
			{#if editing?.id === memory.id}
				<li>{@render editor()}</li>
			{:else}
				<li class="group/memory hover:bg-muted/60 flex items-start gap-2 rounded-md px-2 py-1.5 text-sm">
					<div class="min-w-0 flex-1">
						{#if kind === 'skill'}
							<div class="font-medium">{memory.title}</div>
							<div class="text-muted-foreground line-clamp-2 whitespace-pre-wrap text-xs">{memory.content}</div>
						{:else}
							<div class="whitespace-pre-wrap">{memory.content}</div>
						{/if}
					</div>
					<button
						type="button"
						class="text-muted-foreground hover:text-foreground rounded p-1"
						aria-label="Edit"
						onclick={() => (editing = { id: memory.id, kind, title: memory.title, content: memory.content })}
					>
						<PencilIcon class="size-3.5" />
					</button>
					<button
						type="button"
						class="text-muted-foreground hover:text-destructive rounded p-1"
						aria-label="Forget"
						onclick={() => remove(memory)}
					>
						<XIcon class="size-3.5" />
					</button>
				</li>
			{/if}
		{:else}
			<li class="text-muted-foreground px-2 text-sm">
				{kind === 'fact' ? 'Nothing yet.' : 'No skills yet: ask the agent to remember how you like something done.'}
			</li>
		{/each}
		{#if editing && !editing.id && editing.kind === kind}
			<li>{@render editor()}</li>
		{/if}
	</ul>
{/snippet}

<div class="flex min-h-0 flex-col gap-5 overflow-y-auto">
	<p class="text-muted-foreground text-sm">
		What the agent remembers about you, in every chat. It saves these as you talk; you can edit or remove them here.
	</p>
	{#if error}
		<p class="text-destructive text-sm">{error}</p>
	{/if}
	{#if memories === null}
		<Spinner />
	{:else}
		<section class="flex flex-col gap-2">
			<div class="flex items-center justify-between">
				<h3 class="text-sm font-medium">Facts</h3>
				<Button size="xs" variant="ghost" onclick={() => (editing = { kind: 'fact', title: '', content: '' })}>
					<PlusIcon /> Add
				</Button>
			</div>
			{@render list(facts, 'fact')}
		</section>
		<section class="flex flex-col gap-2">
			<div class="flex items-center justify-between">
				<h3 class="text-sm font-medium">Skills</h3>
				<Button size="xs" variant="ghost" onclick={() => (editing = { kind: 'skill', title: '', content: '' })}>
					<PlusIcon /> Add
				</Button>
			</div>
			{@render list(skills, 'skill')}
		</section>
	{/if}
</div>
