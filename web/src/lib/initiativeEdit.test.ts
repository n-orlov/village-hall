import { describe, expect, it } from 'vitest';
import { changedFields, initiativeButtons, initiativeCloseAction, initiativeDirty, initiativeLocked, normalised, savedForm } from './initiativeEdit';
import { buttonStates, closeAction, fieldsLocked, startSession } from './taskEditSession';
import type { InitiativeEdit } from './initiatives';

const base: InitiativeEdit = { title: 'Plan', description: 'Words.', tags: 'a, b', targetStart: '2026-03-01', targetEnd: '' };
const with_ = (change: Partial<InitiativeEdit>): InitiativeEdit => ({ ...base, ...change });

describe('initiativeDirty', () => {
  it('is false for an untouched form', () => {
    expect(initiativeDirty(base, { ...base })).toBe(false);
    expect(changedFields(base, base)).toEqual([]);
  });

  it.each([
    ['title', { title: 'Plan 2' }],
    ['description', { description: 'Other.' }],
    ['tags', { tags: 'a, c' }],
    ['targetStart', { targetStart: '2026-04-01' }],
    ['targetEnd', { targetEnd: '2026-06-01' }],
  ] as const)('is true when only the %s differs, and names it', (field, change) => {
    expect(initiativeDirty(base, with_(change))).toBe(true);
    expect(changedFields(base, with_(change))).toEqual([field]);
  });

  it('counts a cleared target as a change', () => {
    expect(changedFields(base, with_({ targetStart: '' }))).toEqual(['targetStart']);
  });

  it('does not count blanks around text or spacing and blanks in the tag line', () => {
    expect(initiativeDirty(base, with_({ title: '  Plan ', description: 'Words.\n', tags: ' a ,b,, ', targetStart: ' 2026-03-01 ' }))).toBe(false);
  });

  it('counts a changed tag order as a change', () => {
    expect(changedFields(base, with_({ tags: 'b, a' }))).toEqual(['tags']);
  });

  it('is clean again when an edit is typed back', () => {
    expect(initiativeDirty(base, with_({ title: 'Plan' }))).toBe(false);
  });
});

describe('initiativeButtons', () => {
  it('disables Apply and Save and close on a clean form, keeps Cancel', () => {
    expect(initiativeButtons(base, base, false)).toEqual({ apply: false, saveAndClose: false, cancel: true });
  });

  it('enables Apply and Save and close on a dirty form', () => {
    expect(initiativeButtons(base, with_({ title: 'X' }), false)).toEqual({ apply: true, saveAndClose: true, cancel: true });
  });

  it('disables Apply and Save and close while a save is in flight, even on a dirty form', () => {
    expect(initiativeButtons(base, with_({ title: 'X' }), true)).toEqual({ apply: false, saveAndClose: false, cancel: true });
  });

  it('gives the task dialog\'s answer for the same case: dirty and idle enables, clean or saving disables', () => {
    const task = { title: 'T', description: '', kind: 'work' as const, status: 'open' as const, updated_at: 'u', tags: [] };
    const session = startSession(task);
    const dirtySession = { ...session, form: { ...session.form, title: 'U' } };
    expect(buttonStates(dirtySession, false, '').apply).toBe(initiativeButtons(base, with_({ title: 'X' }), false).apply);
    expect(buttonStates(session, false, '').apply).toBe(initiativeButtons(base, base, false).apply);
    expect(buttonStates(dirtySession, true, '').apply).toBe(initiativeButtons(base, with_({ title: 'X' }), true).apply);
    expect(closeAction(dirtySession, '')).toBe(initiativeCloseAction(base, with_({ title: 'X' })));
  });
});

describe('initiativeCloseAction and initiativeLocked', () => {
  it('closes a clean form at once and asks about a dirty one', () => {
    expect(initiativeCloseAction(base, base)).toBe('close');
    expect(initiativeCloseAction(base, with_({ description: 'x' }))).toBe('confirm');
  });

  it('locks the fields exactly while saving', () => {
    expect(initiativeLocked(true)).toBe(true);
    expect(initiativeLocked(false)).toBe(false);
    expect(initiativeLocked(true)).toBe(fieldsLocked(true, ''));
  });
});

describe('savedForm', () => {
  it('re-bases on the values as a save read them, which makes the form clean', () => {
    const typed = with_({ title: ' New ', tags: 'x,y ,', targetEnd: ' 2026-07-01' });
    const after = savedForm(typed);
    expect(after).toEqual({ title: 'New', description: 'Words.', tags: 'x, y', targetStart: '2026-03-01', targetEnd: '2026-07-01' });
    expect(initiativeDirty(after, typed)).toBe(false);
    expect(normalised(after)).toEqual(after);
  });
});
