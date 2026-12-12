import { describe, expect, it } from 'vitest';

import { freshSnippet, gapLabel, splitReply } from './mail-thread';

describe('mail-thread', () => {
  it('folds an Outlook reply header and what follows', () => {
    const body = 'Hi Franklin,\r\n\r\nDo you have any updates?\r\n\r\nBest, Ario\r\n________________________________\r\nFrom: Ario <a@x.ch>\r\nSent: Tuesday, October 27, 2026 9:46 AM\r\nTo: Franklin\r\n\r\nOld text';
    expect(splitReply(body)).toEqual({
      fresh: 'Hi Franklin,\n\nDo you have any updates?\n\nBest, Ario',
      folded: '________________________________\nFrom: Ario <a@x.ch>\nSent: Tuesday, October 27, 2026 9:46 AM\nTo: Franklin\n\nOld text',
    });
  });

  it('folds Gmail and French attributions, even wrapped', () => {
    expect(splitReply('Yes.\n\nOn Tue, 3 Nov 2026 at 09:12, Ana <ana@x.ch> wrote:\n> Can you?').fresh).toBe('Yes.');
    expect(splitReply('Oui.\n\nLe mar. 3 nov. 2026 à 09:12, Ana <ana@x.ch> a écrit :\n> Tu peux ?').fresh).toBe('Oui.');
    expect(splitReply('Sure.\n\nOn Tue, 3 Nov 2026 at 09:12, Ana Klimovic\n<ana@x.ch> wrote:\n> Can you?').fresh).toBe('Sure.');
  });

  it('folds the signature and trailing quoted lines', () => {
    expect(splitReply('Thanks!\n-- \nFranklin\n+41 79').fresh).toBe('Thanks!');
    expect(splitReply('Agreed.\n\n> earlier\n>\n> more').fresh).toBe('Agreed.');
  });

  it('keeps inline quoting and plain bodies whole', () => {
    const inline = '> Can you come?\nYes, at 10.\n> And bring the file?\nSure.';
    expect(splitReply(inline)).toEqual({ fresh: inline, folded: '' });
    expect(splitReply('Just text.')).toEqual({ fresh: 'Just text.', folded: '' });
    expect(splitReply('> only a quote').folded).toBe('');
  });

  it('gives one line of the new words', () => {
    expect(freshSnippet('Hi Ana,\n\nFriday works.\n\nOn Mon, Ana wrote:\n> When?')).toBe('Hi Ana, Friday works.');
    expect(freshSnippet('a'.repeat(300), 20)).toHaveLength(20);
  });

  it('labels the pause between two messages', () => {
    const at = (iso: string, fromMe = false) => ({ sentAt: iso, fromMe });
    expect(gapLabel(at('2026-11-10T14:00:00Z'), at('2026-11-10T14:30:00Z'))).toBe('');
    expect(gapLabel(at('2026-11-10T14:00:00Z'), at('2026-11-10T16:10:00Z'))).toBe('2 h later');
    expect(gapLabel(at('2026-11-10T14:00:00Z'), at('2026-11-13T14:27:00Z'))).toBe('3 days later');
    expect(gapLabel(at('2026-11-14T12:00:00Z', true), at('2026-11-18T12:38:00Z', true)))
      .toBe('Followed up after 4 days without a reply');
    expect(gapLabel(at('2026-10-22T00:13:00Z', true), at('2026-10-23T16:01:00Z', true))).toBe('1 day later');
  });
});
