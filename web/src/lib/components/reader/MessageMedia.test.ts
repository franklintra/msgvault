import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';

import type { ArchiveAttachment } from '../../archive/types';
import MessageMedia from './MessageMedia.svelte';

function attachment(overrides: Partial<ArchiveAttachment>): ArchiveAttachment {
  return { id: 1, filename: '', mimeType: '', sizeBytes: 0, ...overrides };
}

describe('MessageMedia', () => {
  it('shows a linked thumbnail that opens the external copy in a new tab', () => {
    render(MessageMedia, {
      attachments: [attachment({ id: 3, mediaType: 'image', filename: 'IMG_1.jpg', hasThumbnail: true, externalUrl: 'https://photos.example.org/photos/a1' })]
    });
    const link = screen.getByRole('link', { name: 'IMG_1.jpg' });
    expect(link.getAttribute('href')).toBe('https://photos.example.org/photos/a1');
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toContain('noopener');
    expect(screen.getByRole('img', { name: 'IMG_1.jpg' }).getAttribute('src')).toBe('/api/v1/attachments/3/thumbnail');
  });

  it('shows a placeholder tile for media without bytes or thumbnail', () => {
    render(MessageMedia, {
      attachments: [
        attachment({ id: 4, mediaType: 'voice_note', state: 'skipped' }),
        attachment({ id: 5, mediaType: 'video', state: 'unavailable' })
      ]
    });
    const list = screen.getByRole('list', { name: 'Media' });
    expect(list.textContent).toContain('Voice note');
    expect(list.textContent).toContain('not archived');
    expect(list.textContent).toContain('no longer available');
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('offers an archived document for download', () => {
    render(MessageMedia, {
      attachments: [attachment({ id: 6, mediaType: 'document', stored: true, filename: 'contract.pdf', sizeBytes: 2048 })]
    });
    const link = screen.getByRole('link', { name: /contract\.pdf/ });
    expect(link.getAttribute('href')).toBe('/api/v1/files/6/content');
    expect(link.getAttribute('download')).toBe('contract.pdf');
  });
});
