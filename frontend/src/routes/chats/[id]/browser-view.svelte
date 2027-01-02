<script lang="ts">
	import AppWindowIcon from '@lucide/svelte/icons/app-window';
	import HandIcon from '@lucide/svelte/icons/hand';
	import XIcon from '@lucide/svelte/icons/x';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';

	let { chatId, onclose }: { chatId: string; onclose: () => void } = $props();

	type StreamMessage = {
		type: string;
		data?: string;
		url?: string;
		held?: boolean;
		mine?: boolean;
		metadata?: { deviceWidth: number; deviceHeight: number };
		tabs?: { active: boolean; url: string }[];
	};

	let status = $state<'connecting' | 'live' | 'unavailable'>('connecting');
	let url = $state('');
	let held = $state(false);
	let mine = $state(false);
	let visible = $state(true);
	let canvas = $state<HTMLCanvasElement>();
	let socket: WebSocket | null = null;
	// The page's size in CSS pixels, which input coordinates are in.
	let device = { width: 0, height: 0 };
	let pasteError = $state('');

	// agent-browser inserts at most this much text at once.
	const maxPasteBytes = 1 << 20;

	$effect(() => {
		const update = () => (visible = document.visibilityState === 'visible');
		update();
		document.addEventListener('visibilitychange', update);
		return () => document.removeEventListener('visibilitychange', update);
	});

	// The stream keeps the chat's machine awake, so it is only open while the
	// view is visible.
	$effect(() => {
		if (!visible) return;
		let closed = false;
		let retry: ReturnType<typeof setTimeout> | undefined;
		const connect = () => {
			const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
			const ws = new WebSocket(`${scheme}//${location.host}/api/chats/${chatId}/browser/stream`);
			socket = ws;
			ws.onmessage = (e) => receive(e.data);
			ws.onclose = () => {
				socket = null;
				mine = false;
				if (closed) return;
				status = 'connecting';
				retry = setTimeout(connect, 2000);
			};
		};
		status = 'connecting';
		connect();
		return () => {
			closed = true;
			clearTimeout(retry);
			socket?.close();
			socket = null;
		};
	});

	function receive(raw: string) {
		let msg: StreamMessage;
		try {
			msg = JSON.parse(raw);
		} catch {
			return;
		}
		switch (msg.type) {
			case 'frame':
				if (msg.metadata) device = { width: msg.metadata.deviceWidth, height: msg.metadata.deviceHeight };
				status = 'live';
				if (msg.data) draw(msg.data);
				break;
			case 'url':
				if (msg.url) url = msg.url;
				break;
			case 'tabs':
				url = msg.tabs?.find((t) => t.active)?.url ?? url;
				break;
			case 'ave.control':
				held = msg.held ?? false;
				mine = msg.mine ?? false;
				break;
			case 'ave.unavailable':
				status = 'unavailable';
				break;
		}
	}

	// Frames arriving while one is decoding replace each other, so a slow
	// device draws the latest page rather than falling behind.
	let drawing = false;
	let pending: string | null = null;
	async function draw(data: string) {
		if (drawing) {
			pending = data;
			return;
		}
		drawing = true;
		try {
			const bytes = Uint8Array.from(atob(data), (c) => c.charCodeAt(0));
			const bitmap = await createImageBitmap(new Blob([bytes], { type: 'image/jpeg' }));
			if (canvas) {
				if (canvas.width !== bitmap.width || canvas.height !== bitmap.height) {
					canvas.width = bitmap.width;
					canvas.height = bitmap.height;
				}
				canvas.getContext('2d')?.drawImage(bitmap, 0, 0);
			}
			bitmap.close();
		} catch {
			// A corrupt frame is skipped; the next one replaces it.
		} finally {
			drawing = false;
		}
		if (pending) {
			const next = pending;
			pending = null;
			draw(next);
		}
	}

	function send(msg: object) {
		if (mine && socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(msg));
	}

	function setControl(take: boolean) {
		if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: take ? 'ave.take' : 'ave.release' }));
		if (take) canvas?.focus();
	}

	function point(e: MouseEvent) {
		const rect = canvas!.getBoundingClientRect();
		const width = device.width || canvas!.width;
		const height = device.height || canvas!.height;
		return {
			x: Math.round(((e.clientX - rect.left) / rect.width) * width),
			y: Math.round(((e.clientY - rect.top) / rect.height) * height)
		};
	}

	function modifiers(e: MouseEvent | KeyboardEvent) {
		return (e.altKey ? 1 : 0) | (e.ctrlKey ? 2 : 0) | (e.metaKey ? 4 : 0) | (e.shiftKey ? 8 : 0);
	}

	const buttonNames = ['left', 'middle', 'right'];

	function mouse(eventType: string, e: PointerEvent, extra: object = {}) {
		send({ type: 'input_mouse', eventType, ...point(e), modifiers: modifiers(e), ...extra });
	}

	function onpointerdown(e: PointerEvent) {
		if (!mine) return;
		e.preventDefault();
		canvas?.focus();
		canvas?.setPointerCapture(e.pointerId);
		mouse('mousePressed', e, { button: buttonNames[e.button] ?? 'left', clickCount: 1 });
	}

	function onpointerup(e: PointerEvent) {
		if (!mine) return;
		mouse('mouseReleased', e, { button: buttonNames[e.button] ?? 'left', clickCount: 1 });
	}

	let moveQueued: PointerEvent | null = null;
	function onpointermove(e: PointerEvent) {
		if (!mine) return;
		if (!moveQueued) {
			requestAnimationFrame(() => {
				if (moveQueued) mouse('mouseMoved', moveQueued, { button: moveQueued.buttons & 1 ? 'left' : 'none' });
				moveQueued = null;
			});
		}
		moveQueued = e;
	}

	// Registered by hand: wheel listeners must not be passive to keep the
	// panel from scrolling instead of the page.
	$effect(() => {
		const el = canvas;
		if (!el) return;
		const onwheel = (e: WheelEvent) => {
			if (!mine) return;
			e.preventDefault();
			send({ type: 'input_mouse', eventType: 'mouseWheel', ...point(e), deltaX: e.deltaX, deltaY: e.deltaY, modifiers: modifiers(e) });
		};
		el.addEventListener('wheel', onwheel, { passive: false });
		return () => el.removeEventListener('wheel', onwheel);
	});

	// The agent's browser has its own clipboard, so a paste shortcut is left to
	// this page, whose paste event sends the user's text instead.
	function isPasteShortcut(e: KeyboardEvent) {
		return (e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'v';
	}

	function key(eventType: 'keyDown' | 'keyUp', e: KeyboardEvent) {
		if (!mine || isPasteShortcut(e)) return;
		e.preventDefault();
		const text = eventType === 'keyDown' ? (e.key === 'Enter' ? '\r' : e.key.length === 1 ? e.key : undefined) : undefined;
		send({ type: 'input_keyboard', eventType, key: e.key, code: e.code, text, modifiers: modifiers(e) });
	}

	function onpaste(e: ClipboardEvent) {
		if (!mine) return;
		e.preventDefault();
		const text = e.clipboardData?.getData('text/plain') ?? '';
		if (!text) return;
		if (new TextEncoder().encode(text).length > maxPasteBytes) {
			pasteError = "That's over 1 MB, too much to paste into the browser.";
			return;
		}
		pasteError = '';
		send({ type: 'input_insert_text', text });
	}
</script>

<div class="flex h-full min-h-0 flex-col gap-3">
	<div class="flex items-center gap-2">
		<AppWindowIcon class="text-muted-foreground size-4 shrink-0" />
		<div class="text-muted-foreground min-w-0 flex-1 truncate font-mono text-xs" title={url}>
			{url || 'Browser'}
		</div>
		{#if status === 'live'}
			{#if mine}
				<Button size="sm" onclick={() => setControl(false)}>Hand back</Button>
			{:else}
				<Button size="sm" variant="outline" onclick={() => setControl(true)}>
					<HandIcon />
					{held ? 'Take over' : 'Take control'}
				</Button>
			{/if}
		{/if}
		<Button size="icon-sm" variant="ghost" aria-label="Close browser view" onclick={onclose}>
			<XIcon />
		</Button>
	</div>

	<div
		class={[
			'bg-muted/40 relative flex min-h-48 flex-1 items-center justify-center overflow-hidden rounded-lg border',
			mine ? 'border-primary ring-primary/30 ring-2' : 'border-border'
		]}
	>
		<canvas
			bind:this={canvas}
			tabindex="0"
			aria-label="Live view of the agent's browser"
			class={[
				'h-auto max-h-full w-full object-contain outline-none',
				status !== 'live' && 'invisible',
				mine ? 'cursor-default touch-none' : 'cursor-not-allowed'
			]}
			{onpointerdown}
			{onpointerup}
			{onpointermove}
			onkeydown={(e) => key('keyDown', e)}
			onkeyup={(e) => key('keyUp', e)}
			{onpaste}
			oncontextmenu={(e) => mine && e.preventDefault()}
		></canvas>
		{#if status !== 'live'}
			<div class="text-muted-foreground absolute inset-0 flex flex-col items-center justify-center gap-2 p-6 text-center text-sm">
				{#if status === 'connecting'}
					<Spinner />
					Connecting to the browser…
				{:else}
					<AppWindowIcon class="size-6" />
					The browser isn't open yet. It appears here when the agent uses it.
				{/if}
			</div>
		{/if}
	</div>

	<p class="text-muted-foreground text-xs">
		{#if mine}
			You're in control; the agent waits until you hand back.
		{:else if held}
			Someone else has control of the browser.
		{:else}
			Watching live. Take control to click and type, e.g. to log in.
		{/if}
	</p>
	{#if mine && pasteError}
		<p class="text-destructive text-xs">{pasteError}</p>
	{/if}
</div>
