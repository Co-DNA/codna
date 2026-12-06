import { afterEach, describe, expect, it, vi } from 'vitest';
import { clock, cutShortBrief, cutShortWords, fileSize, isRecording, markSpeakers, meetingTitle, namedByVoice, openCall, plannedFor, speakersOf, transcriptionWords } from './recordings';

describe('recordings', () => {
  it('writes times in a recording as people do', () => {
    expect(clock(0)).toBe('0:00');
    expect(clock(5_400)).toBe('0:05');
    expect(clock(760_000)).toBe('12:40');
    expect(clock(3_754_000)).toBe('1:02:34');
  });

  it('sends audio and video as recordings, and the rest as files', () => {
    const file = (name: string, type: string) => new File([new Uint8Array(1)], name, { type });
    expect(isRecording(file('call.m4a', 'audio/mp4'))).toBe(true);
    expect(isRecording(file('meeting.mov', ''))).toBe(true);
    expect(isRecording(file('notes.md', 'text/markdown'))).toBe(false);
    expect(isRecording(file('scan.pdf', 'application/pdf'))).toBe(false);
  });

  it('says where a transcript stands', () => {
    expect(transcriptionWords({ status: 'transcribing', progress: 0.42 })).toBe('Being transcribed, 42%');
    expect(transcriptionWords({ status: 'failed', error: 'No sound in it.' })).toBe('Not transcribed: No sound in it.');
    expect(transcriptionWords({ status: 'untranscribed' })).toBe('Kept, not transcribed');
    expect(transcriptionWords({ status: 'meeting' })).toBe('Meeting in progress');
  });
});

describe('a file cut short', () => {
  it('writes sizes as a file manager does', () => {
    expect(fileSize(80_632)).toBe('81 KB');
    expect(fileSize(1_234_567)).toBe('1.2 MB');
    expect(fileSize(12_205_481)).toBe('12 MB');
    expect(fileSize(335_902_932)).toBe('336 MB');
    expect(fileSize(2_100_000_000)).toBe('2.1 GB');
  });

  it('says how much is here and what to do', () => {
    const teams = { bytes: 12_205_481, cut_short: { whole_bytes: 335_902_932, length_seconds: 2478.5, sound_seconds: 200.1 } };
    expect(cutShortWords(teams)).toBe(
      'This file is cut short: it says it is 41:18 long, but only its first 3:20 is here (12 MB of 336 MB). ' +
        'Download it again, check it comes to about 336 MB, and upload that.',
    );
    expect(cutShortBrief(teams)).toBe('Cut short: only the first 3:20 of 41:18 is in this file');

    const lostIndex = { bytes: 1_200_000, cut_short: { whole_bytes: 4_500_000 } };
    expect(cutShortWords(lostIndex)).toBe(
      'This file is cut short: part of it is missing (1.2 MB of 4.5 MB). Download it again, check it comes to about 4.5 MB, and upload that.',
    );
    expect(cutShortBrief(lostIndex)).toBe('Cut short: only 1.2 MB of 4.5 MB is in this file');

    const fragmented = { bytes: 900_000, cut_short: { length_seconds: 3600 } };
    expect(cutShortWords(fragmented)).toBe(
      'This file is cut short: it says it is 1:00:00 long, but only part of it is here. Download it again, and upload the whole file.',
    );
    expect(cutShortBrief(fragmented)).toBe('Cut short: part of this file is missing');

    expect(cutShortWords({ bytes: 700_000, cut_short: { whole_bytes: 2e9, length_seconds: 9000, sound_seconds: 0 } }))
      .toMatch(/^This file is cut short: it says it is 2:30:00 long, but none of its sound is here \(700 KB of 2\.0 GB\)/);
    expect(cutShortWords({ bytes: 5 })).toBeNull();
    expect(cutShortBrief({ bytes: 5 })).toBeNull();
  });
});

describe('plannedFor', () => {
  const now = new Date(2026, 10, 9, 15, 20);
  it('says today and tomorrow by the reader’s own calendar', () => {
    expect(plannedFor(new Date(2026, 10, 9, 18, 0), now)).toBe('today at 18:00');
    expect(plannedFor(new Date(2026, 10, 10, 9, 5), now)).toBe('tomorrow at 09:05');
  });
  it('names the day further ahead, and the year when it is not this one', () => {
    expect(plannedFor(new Date(2026, 10, 17, 15, 0), now)).toBe('Tue 17 Nov at 15:00');
    expect(plannedFor(new Date(2027, 0, 5, 11, 30), now)).toBe('Tue 5 Jan 2027 at 11:30');
  });
});

describe('meetingTitle', () => {
  it('names a meeting by when it started, in local time', () => {
    expect(meetingTitle(new Date(2026, 9, 19, 15, 30))).toBe('Meeting, 19 Oct 15:30');
    expect(meetingTitle(new Date(2026, 0, 5, 9, 4))).toBe('Meeting, 5 Jan 09:04');
  });
});

describe('openCall', () => {
  afterEach(() => vi.unstubAllGlobals());

  // A tab opened only after the server answers is a pop-up a browser blocks,
  // so it is opened first, cut off from this page, and pointed at the call.
  function stubTab() {
    const tab = { opener: {} as unknown, location: { href: '' }, close: vi.fn() };
    const open = vi.fn(() => tab);
    vi.stubGlobal('window', { open });
    return { tab, open };
  }

  it('opens the tab before asking for the link, then points it at the call', async () => {
    const { tab, open } = stubTab();
    let openedFirst = false;
    const ok = await openCall(async () => {
      openedFirst = open.mock.calls.length === 1;
      return 'https://meet.example/j/ticket';
    });
    expect(ok).toBe(true);
    expect(openedFirst).toBe(true);
    expect(tab.opener).toBeNull();
    expect(tab.location.href).toBe('https://meet.example/j/ticket');
  });

  it('closes the tab when there is no link, or asking failed', async () => {
    const { tab } = stubTab();
    expect(await openCall(async () => undefined)).toBe(false);
    expect(tab.close).toHaveBeenCalledTimes(1);
    await expect(openCall(async () => Promise.reject(new Error('down')))).rejects.toThrow('down');
    expect(tab.close).toHaveBeenCalledTimes(2);
  });

  it('says so when the browser would not open a tab', async () => {
    vi.stubGlobal('window', { open: vi.fn(() => null) });
    expect(await openCall(async () => 'https://meet.example/j/ticket')).toBe(false);
  });
});

describe('a transcript\'s speakers', () => {
  it('reads who spoke from the frontmatter', () => {
    expect(speakersOf({ speakers: ['Nino Beridze', 'Speaker 2', '', 3] })).toEqual(['Nino Beridze', 'Speaker 2']);
    expect(speakersOf({ speakers: 'Speaker 1' })).toEqual([]);
    expect(speakersOf(undefined)).toEqual([]);
  });

  it('reads which names a voice gave', () => {
    expect(namedByVoice({ recognised_speakers: { 'Nino Beridze': ['Speaker 1'] } })).toEqual(['Nino Beridze']);
    expect(namedByVoice({ recognised_speakers: ['Nino Beridze'] })).toEqual([]);
    expect(namedByVoice({ speakers: ['Speaker 1'] })).toEqual([]);
    expect(namedByVoice(undefined)).toEqual([]);
  });

  it('makes the speaker who opens a paragraph something to press, and nothing else', () => {
    const prose = document.createElement('div');
    prose.innerHTML =
      '<p><em>This file was cut short.</em></p>' +
      '<p><strong>Speaker 1</strong> (0:00) He said <strong>Speaker 2</strong> was late.</p>' +
      '<p><strong>Speaker 2</strong> (0:05) Not me.</p>' +
      '<p>(0:09) So <strong>Speaker 1</strong> says.</p>' +
      '<p><strong>Note</strong> (0:12) not a speaker.</p>' +
      '<blockquote><p><strong>Speaker 1</strong> quoted.</p></blockquote>';
    const picked: string[] = [];
    const undo = markSpeakers(prose, ['Speaker 1', 'Speaker 2'], (s) => picked.push(s));
    const marked = [...prose.querySelectorAll('strong.speaker-name')];
    expect(marked.map((el) => el.textContent)).toEqual(['Speaker 1', 'Speaker 2']);
    expect(marked.every((el) => el.getAttribute('role') === 'button' && el.getAttribute('tabindex') === '0')).toBe(true);

    (marked[1] as HTMLElement).click();
    marked[0].dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    marked[0].dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true }));
    prose.querySelector('em')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    expect(picked).toEqual(['Speaker 2', 'Speaker 1']);

    undo();
    expect(prose.querySelectorAll('.speaker-name, [role], [tabindex], [title]')).toHaveLength(0);
    (marked[1] as HTMLElement).click();
    expect(picked).toHaveLength(2);
  });
});
