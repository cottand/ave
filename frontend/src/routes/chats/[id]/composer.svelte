<script lang="ts">
	import ArrowUpIcon from '@lucide/svelte/icons/arrow-up';
	import { useMessageScroller } from '@shadcn-svelte/primitives/message-scroller';
	import { invalidateAll } from '$app/navigation';
	import ShieldCogIcon from '@lucide/svelte/icons/shield-cog';
	import ShieldOffIcon from '@lucide/svelte/icons/shield-off';
	import ShieldQuestionIcon from '@lucide/svelte/icons/shield-question-mark';
	import { postJSON, putJSON, type ApprovalMode, type Catalog, type Message } from '#lib/api.ts';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import * as Select from '#lib/components/ui/select/index.js';

	let {
		chatId,
		catalog,
		settings,
		awaiting
	}: { chatId: string; catalog: Catalog; settings: Record<string, string>; awaiting: boolean } = $props();

	const modeOptions: { value: ApprovalMode; label: string; icon: typeof ShieldCogIcon }[] = [
		{ value: 'auto', label: 'Auto', icon: ShieldCogIcon },
		{ value: 'ask', label: 'Ask', icon: ShieldQuestionIcon },
		{ value: 'yolo', label: 'Yolo', icon: ShieldOffIcon }
	];
	const currentMode = $derived(modeOptions.find((m) => m.value === mode) ?? modeOptions[1]);

	const scroller = useMessageScroller();

	const efforts = $derived(catalog.efforts ?? []);

	// The pickers start from the chat's saved settings, falling back to the
	// agent's defaults when a saved choice isn't offered by this agent.
	function savedModel() {
		const [kind, id] = (settings[catalog.modelSetting] ?? '').split('/', 2);
		return kind === catalog.kind && catalog.models.some((m) => m.id === id) ? id : catalog.defaultModel;
	}
	function savedEffort() {
		const saved = settings[catalog.effortSetting];
		return saved && (catalog.efforts ?? []).includes(saved) ? saved : catalog.defaultEffort;
	}

	function savedMode(): ApprovalMode {
		const saved = settings[catalog.modeSetting] as ApprovalMode | undefined;
		return saved && catalog.modes.includes(saved) ? saved : catalog.defaultMode;
	}

	let model = $state(savedModel());
	let mode = $state(savedMode());
	let effort = $state(savedEffort());
	let settingsError = $state('');

	async function save(values: Record<string, string>) {
		settingsError = '';
		try {
			await putJSON(`/api/chats/${chatId}/settings`, values);
		} catch (e) {
			settingsError = e instanceof Error ? e.message : String(e);
		}
	}

	let text = $state('');
	let sending = $state(false);
	let sendError = $state('');
	let form = $state<HTMLFormElement | null>(null);

	const canSend = $derived(text.trim().length > 0 && !sending);
	const modelLabel = $derived(catalog.models.find((m) => m.id === model)?.label ?? model);

	function capitalize(s: string) {
		return s.charAt(0).toUpperCase() + s.slice(1);
	}

	async function onSubmit(event: SubmitEvent) {
		event.preventDefault();
		if (!canSend) return;

		sending = true;
		sendError = '';
		try {
			await postJSON<Message>(`/api/chats/${chatId}/messages`, {
				text: text.trim(),
				model,
				effort: efforts.length > 0 ? effort : undefined
			});
			text = '';
			// Sending re-engages following even if the reader had scrolled up.
			scroller.scrollToEnd({ behavior: 'smooth' });
			await invalidateAll();
		} catch (e) {
			sendError = e instanceof Error ? e.message : String(e);
		} finally {
			sending = false;
		}
	}
</script>

<form bind:this={form} onsubmit={onSubmit} class="w-full">
	{#if sendError || settingsError}
		<p class="text-destructive mb-2 text-sm">{sendError || settingsError}</p>
	{/if}
	<InputGroup.Root class="rounded-2xl">
		<InputGroup.Textarea
			bind:value={text}
			placeholder={awaiting ? 'Reply to deny the pending request and redirect the agent…' : 'Write a message…'}
			aria-label="Message"
			class="min-h-14"
			maxlength={10000}
			disabled={sending}
			onkeydown={(event) => {
				if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
					event.preventDefault();
					form?.requestSubmit();
				}
			}}
		/>
		<InputGroup.Addon align="block-end" class="gap-2 pt-1">
			<Select.Root
				type="single"
				bind:value={mode}
				onValueChange={(m) => save({ [catalog.modeSetting]: m })}
			>
				<Select.Trigger
					size="sm"
					aria-label="Approval mode"
					class={['rounded-full', mode === 'yolo' && 'text-destructive border-destructive/40']}
				>
					<currentMode.icon />
					{currentMode.label}
				</Select.Trigger>
				<Select.Content>
					{#each modeOptions as option (option.value)}
						<Select.Item value={option.value} label={option.label}>
							<option.icon />
							{option.label}
						</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>
			<div class="ml-auto flex items-center gap-2">
				<Select.Root
					type="single"
					bind:value={model}
					onValueChange={(id) => save({ [catalog.modelSetting]: `${catalog.kind}/${id}` })}
				>
					<Select.Trigger size="sm" aria-label="Model" class="rounded-full">
						{modelLabel}
					</Select.Trigger>
					<Select.Content>
						{#each catalog.models as m (m.id)}
							<Select.Item value={m.id} label={m.label}>{m.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
				{#if efforts.length > 0}
					<Select.Root
						type="single"
						bind:value={effort}
						onValueChange={(e) => save({ [catalog.effortSetting]: e })}
					>
						<Select.Trigger size="sm" aria-label="Effort" class="rounded-full">
							<span class="text-muted-foreground">Effort</span>
							{capitalize(effort)}
						</Select.Trigger>
						<Select.Content>
							{#each efforts as e (e)}
								<Select.Item value={e} label={capitalize(e)}>{capitalize(e)}</Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
				{/if}
				<InputGroup.Button
					type="submit"
					variant="default"
					size="icon-sm"
					disabled={!canSend}
					class="rounded-full"
				>
					<ArrowUpIcon />
					<span class="sr-only">Send</span>
				</InputGroup.Button>
			</div>
		</InputGroup.Addon>
	</InputGroup.Root>
</form>
