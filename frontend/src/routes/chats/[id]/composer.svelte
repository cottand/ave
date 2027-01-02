<script lang="ts">
	import ArrowUpIcon from '@lucide/svelte/icons/arrow-up';
	import { useMessageScroller } from '@shadcn-svelte/primitives/message-scroller';
	import { invalidateAll } from '$app/navigation';
	import ShieldCogIcon from '@lucide/svelte/icons/shield-cog';
	import ShieldOffIcon from '@lucide/svelte/icons/shield-off';
	import ShieldQuestionIcon from '@lucide/svelte/icons/shield-question-mark';
	import {
		postJSON,
		putJSON,
		type ApprovalMode,
		type Catalog,
		type KindCatalog,
		type Message
	} from '#lib/api.ts';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import SlidersHorizontalIcon from '@lucide/svelte/icons/sliders-horizontal';
	import * as Drawer from '#lib/components/ui/drawer/index.js';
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

	// The model picker's value is "<kind>/<model id>", so picking a model picks
	// its agent kind too.
	function kindOf(selected: string): KindCatalog {
		const kind = selected.split('/', 1)[0];
		return catalog.kinds.find((k) => k.kind === kind) ?? defaultKind;
	}
	const defaultKind = $derived(catalog.kinds.find((k) => k.kind === catalog.defaultKind) ?? catalog.kinds[0]);

	// The pickers start from the chat's saved settings, falling back to the
	// defaults when a saved choice isn't available now.
	function savedModel() {
		const saved = settings[catalog.modelSetting] ?? '';
		const [kind, id] = saved.split('/', 2);
		const k = catalog.kinds.find((c) => c.kind === kind);
		return k?.models.some((m) => m.id === id) ? saved : `${defaultKind.kind}/${defaultKind.defaultModel}`;
	}
	function savedEffort(k: KindCatalog) {
		const saved = settings[k.effortSetting];
		return saved && (k.efforts ?? []).includes(saved) ? saved : k.defaultEffort;
	}

	function savedMode(): ApprovalMode {
		const saved = settings[catalog.modeSetting] as ApprovalMode | undefined;
		return saved && catalog.modes.includes(saved) ? saved : catalog.defaultMode;
	}

	let model = $state(savedModel());
	let mode = $state(savedMode());
	// Each kind remembers its own effort.
	let efforts = $state(savedEfforts());
	function savedEfforts(): Record<string, string> {
		return Object.fromEntries(catalog.kinds.map((k) => [k.kind, savedEffort(k)]));
	}

	const kind = $derived(kindOf(model));
	const effortLevels = $derived(kind.efforts ?? []);
	const effort = $derived(efforts[kind.kind] ?? kind.defaultEffort);
	let settingsError = $state('');
	let settingsOpen = $state(false);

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
	const modelLabel = $derived(kind.models.find((m) => `${kind.kind}/${m.id}` === model)?.label ?? model);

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
				effort: effortLevels.length > 0 ? effort : undefined,
				timezone: Intl.DateTimeFormat().resolvedOptions().timeZone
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

{#snippet modePicker(triggerClass: string)}
	<Select.Root type="single" bind:value={mode} onValueChange={(m) => save({ [catalog.modeSetting]: m })}>
		<Select.Trigger
			size="sm"
			aria-label="Approval mode"
			class={[triggerClass, mode === 'yolo' && 'text-destructive border-destructive/40']}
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
{/snippet}

{#snippet modelPicker(triggerClass: string)}
	<Select.Root type="single" bind:value={model} onValueChange={(value) => save({ [catalog.modelSetting]: value })}>
		<Select.Trigger size="sm" aria-label="Model" class={triggerClass}>
			{modelLabel}
			{#if catalog.kinds.length > 1}
				<span class="text-muted-foreground">{kind.shortLabel}</span>
			{/if}
		</Select.Trigger>
		<Select.Content>
			{#each catalog.kinds as k, i (k.kind)}
				{#if i > 0}
					<Select.Separator />
				{/if}
				<Select.Group>
					<Select.GroupHeading>{k.label}</Select.GroupHeading>
					{#each k.models as m (m.id)}
						<Select.Item value={`${k.kind}/${m.id}`} label={m.label}>{m.label}</Select.Item>
					{/each}
				</Select.Group>
			{/each}
		</Select.Content>
	</Select.Root>
{/snippet}

{#snippet effortPicker(triggerClass: string)}
	<Select.Root
		type="single"
		value={effort}
		onValueChange={(e) => {
			efforts[kind.kind] = e;
			save({ [kind.effortSetting]: e });
		}}
	>
		<Select.Trigger size="sm" aria-label="Effort" class={triggerClass}>
			<span class="text-muted-foreground">Effort</span>
			{capitalize(effort)}
		</Select.Trigger>
		<Select.Content>
			{#each effortLevels as e (e)}
				<Select.Item value={e} label={capitalize(e)}>{capitalize(e)}</Select.Item>
			{/each}
		</Select.Content>
	</Select.Root>
{/snippet}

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
				// Touch keyboards have no handy Shift+Return, so there Return adds a line and the button sends.
				const returnSends = matchMedia('(pointer: fine)').matches;
				if (event.key === 'Enter' && returnSends && !event.shiftKey && !event.isComposing) {
					event.preventDefault();
					form?.requestSubmit();
				}
			}}
		/>
		<InputGroup.Addon align="block-end" class="gap-2 pt-1">
			<div class="hidden sm:contents">
				{@render modePicker('rounded-full')}
			</div>
			<!-- On narrow screens the pickers move into a sheet that swipes up. -->
			<Drawer.Root bind:open={settingsOpen}>
				<Drawer.Trigger
					class="border-input text-muted-foreground hover:text-foreground flex h-8 min-w-0 items-center gap-1.5 rounded-full border px-3 text-sm sm:hidden"
					aria-label="Chat settings"
				>
					<currentMode.icon class="size-4 shrink-0" />
					<span class="truncate">{modelLabel}</span>
					<SlidersHorizontalIcon class="size-4 shrink-0" />
				</Drawer.Trigger>
				<Drawer.Content>
					<Drawer.Header>
						<Drawer.Title>Chat settings</Drawer.Title>
					</Drawer.Header>
					<div class="flex flex-col gap-4 px-4 pb-8">
						<div class="flex flex-col gap-1.5">
							<span class="text-muted-foreground text-xs font-medium">Tool approvals</span>
							{@render modePicker('w-full justify-start [&>svg:last-child]:ms-auto')}
						</div>
						<div class="flex flex-col gap-1.5">
							<span class="text-muted-foreground text-xs font-medium">Model</span>
							{@render modelPicker('w-full justify-start [&>svg:last-child]:ms-auto')}
						</div>
						{#if effortLevels.length > 0}
							<div class="flex flex-col gap-1.5">
								<span class="text-muted-foreground text-xs font-medium">Effort</span>
								{@render effortPicker('w-full justify-start [&>svg:last-child]:ms-auto')}
							</div>
						{/if}
					</div>
				</Drawer.Content>
			</Drawer.Root>
			<div class="ml-auto flex items-center gap-2">
				<div class="hidden items-center gap-2 sm:flex">
					{@render modelPicker('rounded-full')}
					{#if effortLevels.length > 0}
						{@render effortPicker('rounded-full')}
					{/if}
				</div>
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
