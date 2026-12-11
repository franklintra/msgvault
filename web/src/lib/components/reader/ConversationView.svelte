<script lang="ts">
  import { overlayScrollbars } from '@kenn-io/kit-ui';
  import { onDestroy, setContext, tick, untrack } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';

  import {
    getConversation as generatedGetConversation,
    getTaskIntegrationStatus,
    getMessage as generatedGetMessage,
  } from '../../api/generated/api/api';
  import type { MessageDetail as GeneratedMessageDetail } from '../../api/generated/models';
  import type { APIClient } from '../../api/client';
  import type { ArchiveMessageDetail } from '../../archive/types';
  import { ArchiveMessageLoader } from '../../archive/message-loader.svelte';
  import type { MessageViewMode } from '../../archive/types';
  import { isEmailMessageType } from '../../explore/models';
  import MessageCard from './MessageCard.svelte';
  import ChatThread from './ChatThread.svelte';
  import { isChatMessageType } from './chat-thread';
  import { conversationTaskStatusKey, type TaskStatusLoader, type ConversationTaskStatus } from '../tasks/task-status';
  import { reportError, reportAction, reportWhenVisible } from '../../telemetry/actions';

  type APIMessageDetail = GeneratedMessageDetail;

  let {
    client,
    conversationId,
    anchorId,
    titleAnchorId,
    anchorTitle = $bindable(''),
    onAnchorChange = undefined,
    start = undefined,
    end = undefined,
    onOpenPerson = undefined,
    onOpenSettings = undefined,
    onOpenMeeting = undefined,
  }: {
    client: APIClient;
    onOpenPerson?: (participantID: number) => void;
    onOpenSettings?: () => void;
    onOpenMeeting?: (meeting: import('../../api/generated/models').MeetingRef) => void;
    conversationId: number;
    anchorId: number;
    /** Stable message ID whose title names the selected thread. */
    titleAnchorId: number;
    /** Title of the selected message; empty until the window loads. */
    anchorTitle?: string;
    onAnchorChange?: (anchorId: number) => void;
    /** Lower UTC bound (RFC3339, inclusive) restricting the window — e.g. a
     * chat burst's local day. Omit for the default unbounded window. */
    start?: string;
    /** Upper UTC bound (RFC3339, exclusive) restricting the window. */
    end?: string;
  } = $props();

  const apiClient = untrack(() => client);
  const taskStatusController = new AbortController();
  let taskStatus: ReturnType<TaskStatusLoader> | undefined;
  let latestTaskStatus = $state<ConversationTaskStatus['latest']>();
  setContext<ConversationTaskStatus>(conversationTaskStatusKey, {
    load: () => taskStatus ??= getTaskIntegrationStatus({ ...apiClient, signal: taskStatusController.signal }).catch((cause): Awaited<ReturnType<TaskStatusLoader>> => ({
      data: { state: 'unreachable', message: cause instanceof Error ? cause.message : 'Task integration status is unavailable.' },
      response: Response.error(),
    })).then(response => {
      latestTaskStatus = response.data ?? { state: 'unreachable', message: response.error?.message ?? 'Task integration status is unavailable.' };
      return response;
    }).finally(() => { taskStatus = undefined; }),
    get latest() { return latestTaskStatus; },
  });
  onDestroy(() => taskStatusController.abort());
  let scroller = $state<HTMLElement>();
  let messages = $state<APIMessageDetail[]>([]);
  let activeAnchor = $state(0);
  let lastReportedAnchor = 0;
  $effect(() => {
    if (!expanded.has(activeAnchor)) {
      lastReportedAnchor = 0;
      return;
    }
    const message = messages.find((message) => message.id === activeAnchor);
    if (!message || message.body_omitted || loading || error) return;
    let cancelPending = () => {};
    const report = () => {
      cancelPending();
      cancelPending = reportWhenVisible(() => {
        lastReportedAnchor = message.id;
        void reportAction(apiClient, 'message_opened');
      });
    };
    window.addEventListener('focus', report);
    if (message.id !== lastReportedAnchor) untrack(report);
    return () => {
      cancelPending();
      window.removeEventListener('focus', report);
    };
  });
  // The tab follows the opened item. When that item is outside the loaded
  // window, the message the thread opened at names it instead, and the title
  // then stays put while other messages expand.
  let titleKey = '';
  let titleRequestKey = '';
  const titleLoader = new ArchiveMessageLoader();
  let windowAnchorId = $state(0);
  let openedAnchorId = 0;
  let openedTitle = '';
  let openedTitleId = 0;
  $effect(() => {
    const key = `${conversationId}:${titleAnchorId}`;
    if (key !== titleKey) {
      titleLoader.cancel();
      titleKey = key;
      titleRequestKey = '';
      openedAnchorId = untrack(() => anchorId);
      openedTitle = '';
      openedTitleId = 0;
    }
    const anchor = messages.find((message) => message.id === titleAnchorId) ??
      messages.find((message) => message.id === openedAnchorId);
    if (anchor?.id === titleAnchorId && anchor.id !== windowAnchorId) {
      const requestKey = `${key}:${windowAnchorId}`;
      if (requestKey !== titleRequestKey) {
        titleRequestKey = requestKey;
        untrack(() => { void titleLoader.load(apiClient, anchor.id); });
      }
      const detail = titleLoader.detail;
      if (detail?.id === anchor.id) {
        openedTitle = detail.tab_title || '(untitled)';
        openedTitleId = detail.id;
      } else if (openedTitleId !== anchor.id) openedTitle = '';
    } else if (anchor?.id === windowAnchorId) {
      openedTitle = anchor.tab_title || '(untitled)';
      openedTitleId = anchor.id;
    }
    anchorTitle = openedTitle;
  });
  onDestroy(() => { titleLoader.cancel(); anchorTitle = ''; });
  let loading = $state(true);
  let error = $state('');
  let hasBefore = $state(false);
  let hasAfter = $state(false);
  let total = $state(0);
  // Scrolling near either edge of the loaded window pulls the next page of
  // the conversation, so a long chat reads end to end without reopening.
  const edgePage = 50;
  const edgeMargin = 600;
  let loadingEdge = $state<'before' | 'after' | null>(null);
  let edgeError = $state('');
  let viewModes = $state<Record<number, MessageViewMode>>({});
  const expanded = new SvelteSet<number>();
  const taskSetupMessageID = $derived(messages.find(message => expanded.has(message.id) && isEmailMessageType(message.message_type ?? ''))?.id);
  const loadingBodies = new SvelteSet<number>();
  let bodyErrors = $state<Record<number, string>>({});
  const reportedBodyErrors = new Set<number>();
  $effect(() => {
    const pending: (() => void)[] = [];
    for (const id of reportedBodyErrors) {
      if (!bodyErrors[id]) reportedBodyErrors.delete(id);
    }
    for (const message of messages) {
      const id = message.id;
      if (!bodyErrors[id] || !expanded.has(id) || reportedBodyErrors.has(id) || loading || error) continue;
      pending.push(reportError(() => apiClient, () => 'message', undefined, () => reportedBodyErrors.add(id)));
    }
    return () => pending.forEach((cancel) => cancel());
  });
  let controller: AbortController | undefined;
  let generation = 0;
  let loadedWindowKey = '';
  const anchorLoaded = $derived(messages.some((message) => message.id === activeAnchor));
  const loadedIDs = $derived(messages.map((message) => message.id));
  // A chat (WhatsApp, iMessage, SMS…) reads as bubbles; mail and meetings keep the cards.
  const isChat = $derived(messages.length > 0 && messages.every((message) => isChatMessageType(message.message_type)));
  function selectChatMessage(id: number): void {
    ensureBody(id);
    if (id === activeAnchor) return;
    activeAnchor = id;
    onAnchorChange?.(id);
  }
  $effect(() => { if (error) return reportError(() => apiClient, () => 'message'); });

  // Expansion is local: a new anchor that is already inside the loaded
  // window expands in place without refetching. A different conversation,
  // different bounds, or an anchor outside the window reloads it.
  $effect(() => {
    const requestedConversation = conversationId;
    const requestedAnchor = anchorId;
    const requestedStart = start;
    const requestedEnd = end;
    const windowKey = `${requestedConversation}\0${requestedStart ?? ''}\0${requestedEnd ?? ''}`;
    if (windowKey === loadedWindowKey && untrack(() => messages.some((message) => message.id === requestedAnchor))) {
      activeAnchor = requestedAnchor;
      untrack(() => {
        expanded.add(requestedAnchor);
        ensureBody(requestedAnchor);
      });
      void revealAnchor(requestedAnchor);
      return;
    }
    activeAnchor = requestedAnchor;
    // The target differs from the loaded window (another conversation, other
    // bounds, or an anchor outside the slice), so the on-screen thread is
    // stale — drop it now so the loading state shows instead of the previous
    // conversation lingering under the new title while the request pends.
    messages = [];
    void loadConversation(windowKey, requestedConversation, requestedAnchor, requestedStart, requestedEnd);
  });

  onDestroy(() => {
    generation += 1;
    controller?.abort();
  });

  function errorMessage(value: unknown, fallback: string): string {
    return typeof value === 'object' && value !== null && 'message' in value ? String(value.message) : fallback;
  }

  async function loadConversation(
    windowKey: string,
    requestedConversation: number,
    requestedAnchor: number,
    requestedStart: string | undefined,
    requestedEnd: string | undefined,
  ): Promise<void> {
    generation += 1;
    const requestGeneration = generation;
    controller?.abort();
    const requestController = new AbortController();
    controller = requestController;
    loading = true;
    error = '';
    try {
      const {
        data,
        error: responseError,
        response,
      } = await generatedGetConversation(
        { id: requestedConversation },
        {
          anchor: requestedAnchor,
          before: 25,
          after: 25,
          ...(requestedStart ? { start: requestedStart } : {}),
          ...(requestedEnd ? { end: requestedEnd } : {}),
        },
        { ...apiClient, signal: requestController.signal },
      );
      if (requestGeneration !== generation || requestController.signal.aborted) return;
      loading = false;
      if (!data) {
        messages = [];
        loadedWindowKey = '';
        error = errorMessage(responseError, `Could not load conversation (${response.status})`);
        return;
      }
      messages = data.messages ?? [];
      windowAnchorId = data.anchor_id;
      activeAnchor = data.anchor_id;
      hasBefore = data.has_before;
      hasAfter = data.has_after;
      total = data.total;
      loadedWindowKey = windowKey;
      loadingEdge = null;
      edgeError = '';
      expanded.clear();
      expanded.add(data.anchor_id);
      loadingBodies.clear();
      bodyErrors = {};
      ensureBody(data.anchor_id);
      void revealAnchor(data.anchor_id);
    } catch (requestError) {
      if (
        requestGeneration !== generation ||
        requestController.signal.aborted ||
        (requestError instanceof DOMException && requestError.name === 'AbortError')
      )
        return;
      loading = false;
      messages = [];
      loadedWindowKey = '';
      const detail = requestError instanceof Error && requestError.message ? `: ${requestError.message}` : '';
      error = `Conversation network error${detail}`;
    }
  }

  async function revealAnchor(id: number): Promise<void> {
    await tick();
    const card = scroller?.querySelector<HTMLElement>(`[data-message-id="${id}"]`);
    if (!card || !scroller) return;
    scroller.scrollTop = Math.max(0, card.offsetTop - 8);
    // A short window may not fill the pane, so no scroll would ever fire.
    checkEdges();
  }

  function checkEdges(): void {
    if (!scroller || loading || loadingEdge || edgeError || messages.length === 0) return;
    if (hasBefore && scroller.scrollTop < edgeMargin) void loadEdge('before');
    else if (hasAfter && scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < edgeMargin) void loadEdge('after');
  }

  async function loadEdge(direction: 'before' | 'after'): Promise<void> {
    const edge = direction === 'before' ? messages[0] : messages.at(-1);
    if (!edge) return;
    const requestGeneration = generation;
    loadingEdge = direction;
    edgeError = '';
    try {
      const { data, error: responseError, response } = await generatedGetConversation(
        { id: conversationId },
        {
          anchor: edge.id,
          before: direction === 'before' ? edgePage : 0,
          after: direction === 'after' ? edgePage : 0,
          ...(start ? { start } : {}),
          ...(end ? { end } : {}),
        },
        apiClient,
      );
      if (requestGeneration !== generation) return;
      if (!data) {
        edgeError = errorMessage(responseError, `Could not load more messages (${response.status})`);
        return;
      }
      const known = new Set(messages.map((message) => message.id));
      const fresh = (data.messages ?? []).filter((message) => !known.has(message.id));
      // A page that adds nothing means the edge is reached, whatever the flag says.
      const more = fresh.length > 0;
      if (direction === 'before') {
        // Prepending grows the content above the reader, so shift the scroll
        // by the same height to keep the bubble under their eyes still.
        const previousHeight = scroller?.scrollHeight ?? 0;
        messages = [...fresh, ...messages];
        hasBefore = more && data.has_before;
        await tick();
        if (scroller) scroller.scrollTop += scroller.scrollHeight - previousHeight;
      } else {
        messages = [...messages, ...fresh];
        hasAfter = more && data.has_after;
      }
      total = data.total;
    } catch (requestError) {
      if (requestGeneration !== generation) return;
      const detail = requestError instanceof Error && requestError.message ? `: ${requestError.message}` : '';
      edgeError = `Could not load more messages${detail}`;
    } finally {
      if (requestGeneration === generation) loadingEdge = null;
    }
    if (requestGeneration === generation) {
      await tick();
      checkEdges();
    }
  }

  function retryEdges(): void {
    edgeError = '';
    checkEdges();
  }

  function toggleMessage(id: number): void {
    if (expanded.has(id)) {
      expanded.delete(id);
      return;
    }
    expanded.add(id);
    ensureBody(id);
    if (id !== activeAnchor) {
      activeAnchor = id;
      onAnchorChange?.(id);
    }
  }

  // Bodies past the server's inline budget arrive flagged body_omitted with
  // only a snippet; the full body loads on demand through the single-message
  // endpoint when the card expands.
  function ensureBody(id: number): void {
    const message = messages.find((entry) => entry.id === id);
    if (!message?.body_omitted || loadingBodies.has(id)) return;
    void loadBody(id);
  }

  async function loadBody(id: number): Promise<void> {
    const requestGeneration = generation;
    loadingBodies.add(id);
    if (id in bodyErrors) {
      const { [id]: _cleared, ...rest } = bodyErrors;
      bodyErrors = rest;
    }
    try {
      const { data, error: responseError, response } = await generatedGetMessage({ id }, apiClient);
      if (requestGeneration !== generation) return;
      if (!data) {
        bodyErrors = {
          ...bodyErrors,
          [id]: errorMessage(responseError, `Could not load message body (${response.status})`),
        };
        return;
      }
      messages = messages.map((entry) =>
        entry.id === id ? { ...entry, body: data.body, body_html: data.body_html, body_omitted: false } : entry,
      );
    } catch (requestError) {
      if (requestGeneration !== generation) return;
      const detail = requestError instanceof Error && requestError.message ? `: ${requestError.message}` : '';
      bodyErrors = { ...bodyErrors, [id]: `Could not load message body${detail}` };
    } finally {
      loadingBodies.delete(id);
    }
  }

  function changeViewMode(id: number, mode: MessageViewMode): void {
    viewModes = { ...viewModes, [id]: mode };
  }

  function archiveDetail(message: APIMessageDetail): ArchiveMessageDetail {
    return {
      id: message.id,
      conversationId: message.conversation_id ?? conversationId,
      subject: message.subject,
      sender: message.is_from_me ? 'You' : message.from,
      senderParticipantID: message.is_from_me ? undefined : message.from_participant_id,
      recipientParticipants: message.to_participants?.map((recipient) => ({ display: recipient.display, participantID: recipient.participant_id })),
      recipients: message.to ?? [],
      sentAt: message.sent_at,
      snippet: message.snippet,
      messageType: message.message_type,
      relatedMessageId: message.related_message_id,
      fromMe: message.is_from_me,
      bodyOmitted: message.body_omitted,
      body: message.body,
      bodyHtml: message.body_html,
      attachments: (message.attachments ?? []).map((attachment) => ({
        id: attachment.id,
        stored: Boolean(attachment.content_hash),
        filename: attachment.filename,
        mimeType: attachment.mime_type,
        sizeBytes: attachment.size_bytes,
        mediaType: attachment.media_type,
        state: attachment.state,
        externalUrl: attachment.external_url,
        hasThumbnail: attachment.has_thumbnail,
      })),
    };
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -- the thread scroller is
     a keyboard-scrollable reading surface and the focus target Escape
     returns to from inside an archived content frame. -->
<section class="conversation-view" aria-label="Conversation thread" tabindex="0" bind:this={scroller} onscroll={checkEdges} {@attach overlayScrollbars()}>
  {#if loading && messages.length === 0}
    <p role="status">Loading conversation…</p>
  {:else if error}
    <p role="alert">{error}</p>
  {:else}
    {#if hasBefore}
      <p class="bounded" role="status">
        {#if loadingEdge === 'before'}Loading earlier messages…{:else}Earlier messages load as you scroll up{total > 0 ? ` — ${messages.length} of ${total} loaded` : ''}.{/if}
      </p>
    {/if}
    {#if isChat}
      <ChatThread
        client={apiClient}
        messages={messages.map(archiveDetail)}
        title={messages.find((message) => message.conversation_title)?.conversation_title ?? ''}
        activeId={activeAnchor}
        bodyPending={(id) => loadingBodies.has(id)}
        onSelect={selectChatMessage}
        onLoadBody={ensureBody}
        onOpenPerson={onOpenPerson ? (participantID, messageID) => {
          onAnchorChange?.(messageID);
          onOpenPerson?.(participantID);
        } : undefined}
        {onOpenSettings}
      />
    {:else}
    <div class="message-thread">
      {#each messages as message (message.id)}
        <MessageCard
          onOpenPerson={onOpenPerson ? (participantID) => {
            onAnchorChange?.(message.id);
            onOpenPerson?.(participantID);
          } : undefined}
          {onOpenSettings}
          {onOpenMeeting}
          client={apiClient}
          message={archiveDetail(message)}
          expanded={expanded.has(message.id)}
          showTaskSetup={message.id === taskSetupMessageID}
          anchor={message.id === activeAnchor}
          viewMode={viewModes[message.id] ?? 'html'}
          bodyPending={loadingBodies.has(message.id)}
          bodyError={bodyErrors[message.id] ?? ''}
          loadedIDs={loadedIDs}
          onToggle={toggleMessage}
          onViewModeChange={changeViewMode}
        />
      {/each}
    </div>
    {/if}
    {#if edgeError}
      <p class="bounded" role="alert">{edgeError} <button type="button" class="retry" onclick={retryEdges}>Try again</button></p>
    {/if}
    {#if hasAfter}
      <p class="bounded" role="status">
        {loadingEdge === 'after' ? 'Loading later messages…' : 'Later messages load as you scroll down.'}
      </p>
    {/if}
    {#if !anchorLoaded}
      <p role="alert">The selected message is not available in this conversation window.</p>
    {/if}
  {/if}
</section>

<style>
  .conversation-view {
    position: relative;
    display: flex;
    min-height: 0;
    flex: 1;
    flex-direction: column;
    overflow: auto;
    outline: none;
  }

  .conversation-view:focus-visible {
    outline: var(--focus-ring);
    outline-offset: -2px;
  }

  .message-thread {
    display: flex;
    flex-direction: column;
  }

  .message-thread > :global(.message-card:last-child) {
    border-bottom: 0;
  }

  .bounded,
  .conversation-view > [role='status'],
  .conversation-view > [role='alert'] {
    margin: 0;
    padding: var(--pane-pad-y) var(--pane-pad-x);
    color: var(--text-muted);
    font-size: var(--font-size-xs);
  }

  .retry {
    padding: 0;
    border: 0;
    background: none;
    color: var(--accent-blue);
    font: inherit;
    cursor: pointer;
    text-decoration: underline;
  }
</style>
