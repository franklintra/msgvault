<script lang="ts">
  import FileText from '@lucide/svelte/icons/file-text';
  import Film from '@lucide/svelte/icons/film';
  import ImageIcon from '@lucide/svelte/icons/image';
  import Mic from '@lucide/svelte/icons/mic';
  import Music from '@lucide/svelte/icons/music';
  import Sticker from '@lucide/svelte/icons/sticker';
  import Video from '@lucide/svelte/icons/video';
  import type { ArchiveAttachment } from '../../archive/types';
  import { formatBytes } from '../../util/format';

  let { attachments }: { attachments: ArchiveAttachment[] } = $props();

  const labels: Record<string, string> = {
    image: 'Photo',
    video: 'Video',
    gif: 'GIF',
    audio: 'Audio',
    voice_note: 'Voice note',
    sticker: 'Sticker',
    document: 'Document'
  };

  function iconFor(mediaType: string | undefined) {
    switch (mediaType) {
      case 'image':
        return ImageIcon;
      case 'video':
        return Video;
      case 'gif':
        return Film;
      case 'audio':
        return Music;
      case 'voice_note':
        return Mic;
      case 'sticker':
        return Sticker;
      default:
        return FileText;
    }
  }

  function note(attachment: ArchiveAttachment): string {
    if (attachment.state === 'unavailable') return 'no longer available';
    if (attachment.externalUrl) return 'open copy';
    return 'not archived';
  }
</script>

<ul class="media" aria-label="Media">
  {#each attachments as attachment (attachment.id)}
    {@const Icon = iconFor(attachment.mediaType)}
    {@const label = labels[attachment.mediaType ?? ''] ?? 'File'}
    <li>
      {#if attachment.hasThumbnail}
        {#if attachment.externalUrl}
          <a class="thumbnail" href={attachment.externalUrl} target="_blank" rel="noopener noreferrer" title={`Open ${label.toLowerCase()} in a new tab`}>
            <img src={`/api/v1/attachments/${attachment.id}/thumbnail`} alt={attachment.filename || label} loading="lazy" />
          </a>
        {:else}
          <span class="thumbnail"><img src={`/api/v1/attachments/${attachment.id}/thumbnail`} alt={attachment.filename || label} loading="lazy" /></span>
        {/if}
      {:else if attachment.stored}
        <a class="chip" href={`/api/v1/files/${attachment.id}/content`} download={attachment.filename}>
          <Icon size={16} aria-hidden="true" />
          <span class="name">{attachment.filename || label}</span>
          {#if attachment.sizeBytes > 0}<span class="size">{formatBytes(attachment.sizeBytes)}</span>{/if}
        </a>
      {:else if attachment.externalUrl}
        <a class="tile" href={attachment.externalUrl} target="_blank" rel="noopener noreferrer">
          <Icon size={20} aria-hidden="true" />
          <span>{label}</span>
          <span class="size">{note(attachment)}</span>
        </a>
      {:else}
        <span class="tile" title={attachment.filename || label}>
          <Icon size={20} aria-hidden="true" />
          <span>{label}</span>
          <span class="size">{note(attachment)}</span>
        </span>
      {/if}
    </li>
  {/each}
</ul>

<style>
  .media {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin: 0;
    padding: 0 var(--pane-pad-x) var(--space-4);
    list-style: none;
  }

  .thumbnail,
  .tile,
  .chip {
    display: flex;
    border: 1px solid var(--border-muted);
    border-radius: var(--radius-md);
    background: var(--bg-surface);
    color: var(--text-secondary);
    font-size: var(--font-size-xs);
    text-decoration: none;
  }

  .thumbnail {
    overflow: hidden;
    max-width: 200px;
  }

  .thumbnail img {
    display: block;
    max-width: 200px;
    max-height: 200px;
    object-fit: cover;
  }

  .tile {
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-1);
    width: 120px;
    height: 96px;
    text-align: center;
  }

  .chip {
    align-items: center;
    gap: var(--space-2);
    max-width: 320px;
    padding: var(--space-2) var(--space-3);
    color: var(--text-primary);
  }

  a.thumbnail:hover,
  a.tile:hover,
  a.chip:hover {
    background: var(--bg-surface-hover);
  }

  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .size {
    color: var(--text-muted);
  }
</style>
