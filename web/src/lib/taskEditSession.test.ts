import { describe, expect, it, vi } from 'vitest';
import { InitiativesError } from './initiatives';
import { addEditLink, removeEditLink } from './taskEdit';
import { TasksApi } from './tasks';
import type { Browser } from './session';
import {
  CONFLICT_MESSAGE,
  addTag,
  buttonStates,
  closeAction,
  dirtyFields,
  fieldDirty,
  fieldsLocked,
  hasUnsaved,
  holdsDialog,
  dialogView,
  isConflict,
  initiativeClosed,
  isDirty,
  onTaskChanged,
  planSave,
  readOnlyReason,
  reload,
  reloadSession,
  rebaseTags,
  removeTag,
  runSave,
  shownError,
  startSession,
  tagSteps,
  takeTypedTag,
  type EditField,
  type EditSession,
  type EditWriter,
  type EditedTask,
} from './taskEditSession';

/** The form rows a task holding `refs` gives: each row knows the stored link it is. */
const asHeld = (refs: readonly { label: string; url: string }[]) => refs.map((ref, stored) => ({ ...ref, stored }));

const task = (extra: Partial<EditedTask> = {}): EditedTask => ({
  title: 'Title',
  description: 'Body',
  kind: 'work',
  status: 'open',
  updated_at: '2026-03-01T10:00:00.000Z',
  tags: ['alpha'],
  ...extra,
});
const watch = (extra: Partial<EditedTask> = {}) => task({ kind: 'watch', cadence_seconds: 900, next_check_at: '2026-03-02T08:30:00Z', ...extra });

const edit = (session: EditSession, form: Partial<EditSession['form']>): EditSession => ({ ...session, form: { ...session.form, ...form } });

describe('a clean form', () => {
  it('has no dirty field, no tag step and nothing to send', () => {
    const s = startSession(watch({ planned_start: '2026-03-01T00:00:00Z', external_refs: [{ label: 'PR', url: 'https://example.com/1' }] }));
    expect(dirtyFields(s)).toEqual([]);
    expect(isDirty(s)).toBe(false);
    expect(planSave(s)).toEqual({ ok: true, steps: [] });
    expect(buttonStates(s, false, '')).toEqual({ apply: false, saveAndClose: false, cancel: true });
    expect(closeAction(s, '')).toBe('close');
  });
});

describe('a field dirtied and restored', () => {
  const pr = { label: 'PR', url: 'https://example.com/1' };
  const cases: [EditField, EditedTask, Partial<EditSession['form']>, Partial<EditSession['form']>][] = [
    ['title', task(), { title: 'Other' }, { title: 'Title' }],
    ['description', task(), { description: 'Else' }, { description: 'Body' }],
    ['plannedStart', task({ planned_start: '2026-03-01T00:00:00Z' }), { plannedStart: '2026-03-05' }, { plannedStart: '2026-03-01' }],
    ['plannedEnd', task({ planned_end: '2026-04-01T00:00:00Z' }), { plannedEnd: '' }, { plannedEnd: '2026-04-01' }],
    ['links', task({ external_refs: [pr] }), { links: [] }, { links: [{ ...pr }] }],
    ['cadence', watch(), { cadence: '2h' }, { cadence: '15m' }],
    ['nextCheck', watch(), { nextCheck: '2026-03-03T09:00' }, { nextCheck: '2026-03-02T08:30' }],
  ];
  it.each(cases)('%s is dirty when changed and clean again when restored, and no other field is dirty', (field, from, changed, restored) => {
    const clean = startSession(from);
    const dirty = edit(clean, changed);
    expect(fieldDirty(dirty, field)).toBe(true);
    expect(dirtyFields(dirty)).toEqual([field]);
    expect(isDirty(dirty)).toBe(true);
    const back = edit(dirty, restored);
    expect(fieldDirty(back, field)).toBe(false);
    expect(dirtyFields(back)).toEqual([]);
    expect(planSave(back)).toEqual({ ok: true, steps: [] });
  });

  it('a half-typed link or one added and removed again is judged by the list that would be saved', () => {
    const s = startSession(task({ external_refs: [pr] }));
    expect(fieldDirty(edit(s, { linkLabel: 'x' }), 'links')).toBe(true);
    expect(fieldDirty(edit(s, { linkLabel: ' ', linkUrl: ' ' }), 'links')).toBe(false);
    expect(fieldDirty(edit(s, { linkLabel: 'Docs', linkUrl: 'https://example.com/d' }), 'links')).toBe(true);
  });

  it('blanks around text are no change, and a work task has no cadence or next check to be dirty', () => {
    const s = startSession(task());
    expect(isDirty(edit(s, { title: ' Title ', description: 'Body\n' }))).toBe(false);
    expect(fieldDirty(edit(s, { cadence: '2h', nextCheck: '2026-01-01T00:00' }), 'cadence')).toBe(false);
    expect(fieldDirty(edit(s, { nextCheck: '2026-01-01T00:00' }), 'nextCheck')).toBe(false);
  });
});

describe('the patch of changed fields', () => {
  it('sends only the fields that changed, with the If-Match of the task it is based on', () => {
    const s = edit(startSession(watch()), { title: ' New ', cadence: '1d' });
    expect(planSave(s)).toEqual({
      ok: true,
      steps: [{ kind: 'patch', body: { title: 'New', cadence_seconds: 86400 }, ifMatch: '2026-03-01T10:00:00.000Z' }],
    });
  });
  it('never sends an untouched link whose stored label or URL carries blanks', () => {
    const padded = { label: ' PR ', url: ' https://example.com/1 ' };
    const s = startSession(task({ external_refs: [padded] }));
    expect(dirtyFields(s)).toEqual([]);
    expect(planSave(s)).toEqual({ ok: true, steps: [] });
    const titled = edit(s, { title: 'New' });
    expect(dirtyFields(titled)).toEqual(['title']);
    expect(planSave(titled)).toEqual({ ok: true, steps: [{ kind: 'patch', body: { title: 'New' }, ifMatch: '2026-03-01T10:00:00.000Z' }] });
  });
  it('refuses a form that cannot be sent and plans no step', () => {
    const s = edit(startSession(watch()), { cadence: '' });
    expect(planSave(s)).toEqual({ ok: false, error: expect.stringContaining('cadence') });
  });
});

describe('tag add and remove', () => {
  it('a typed tag is added after the task has its own, trimmed and lowercased, and nothing is sent yet; its save begins with an empty PATCH', () => {
    const typed = addTag(startSession(task()), '  Beta ');
    expect(typed.ok && typed.session.tags).toEqual(['alpha', 'beta']);
    if (!typed.ok) throw new Error('refused');
    expect(dirtyFields(typed.session)).toEqual(['tags']);
    expect(planSave(typed.session)).toEqual({ ok: true, steps: [
      { kind: 'patch', body: {}, ifMatch: '2026-03-01T10:00:00.000Z' },
      { kind: 'tag', step: { kind: 'add', tag: 'beta' } },
    ] });
  });
  it('removing an own tag plans an empty PATCH with If-Match, then one DELETE', () => {
    const s = removeTag(startSession(task({ tags: ['alpha', 'beta'] })), 'alpha');
    expect(s.tags).toEqual(['beta']);
    expect(planSave(s)).toEqual({ ok: true, steps: [
      { kind: 'patch', body: {}, ifMatch: '2026-03-01T10:00:00.000Z' },
      { kind: 'tag', step: { kind: 'remove', tag: 'alpha' } },
    ] });
  });
  it('adding a tag and then removing the same tag makes no request, and removing then re-adding one makes none either', () => {
    const typed = addTag(startSession(task()), 'beta');
    if (!typed.ok) throw new Error('refused');
    const gone = removeTag(typed.session, 'beta');
    expect(planSave(gone)).toEqual({ ok: true, steps: [] });
    expect(isDirty(gone)).toBe(false);
    const re = addTag(removeTag(startSession(task()), 'alpha'), 'alpha');
    if (!re.ok) throw new Error('refused');
    expect(planSave(re.session)).toEqual({ ok: true, steps: [] });
  });
  it('a tag the form already wants changes nothing', () => {
    const s = startSession(task());
    expect(addTag(s, 'ALPHA')).toEqual({ ok: true, session: s });
  });
  it('orders the removes as held, then the adds as typed', () => {
    expect(tagSteps(['a', 'b', 'c'], ['d', 'b', 'e'])).toEqual([
      { kind: 'remove', tag: 'a' },
      { kind: 'remove', tag: 'c' },
      { kind: 'add', tag: 'd' },
      { kind: 'add', tag: 'e' },
    ]);
  });
  it('re-bases the wanted tags on an answer: a tag added elsewhere is kept, and the changes still to send stay wanted', () => {
    expect(rebaseTags(['alpha', 'gamma'], [])).toEqual(['alpha', 'gamma']);
    expect(rebaseTags(['alpha', 'old', 'gamma'], [{ kind: 'remove', tag: 'old' }, { kind: 'add', tag: 'beta' }])).toEqual(['alpha', 'gamma', 'beta']);
    expect(rebaseTags(['alpha', 'beta'], [{ kind: 'add', tag: 'beta' }])).toEqual(['alpha', 'beta']);
    expect(rebaseTags(['alpha'], [{ kind: 'remove', tag: 'gone' }])).toEqual(['alpha']);
  });
});

describe('the tag grammar refusal', () => {
  it.each(['', '  ', 'Has Space', '-lead', '_lead', 'a'.repeat(41), 'bad/slash', 'ünï'])('refuses %j with a message and leaves the form as it was', (text) => {
    const s = startSession(task());
    const got = addTag(s, text);
    expect(got).toEqual({ ok: false, error: expect.any(String) });
    expect(planSave(s)).toEqual({ ok: true, steps: [] });
  });
  it('accepts the longest tag and every character of the grammar', () => {
    expect(addTag(startSession(task()), `a${'.'.repeat(39)}`).ok).toBe(true);
    expect(addTag(startSession(task()), 'a1._:-').ok).toBe(true);
  });
  it('refuses a 21st own tag, and takes a replacement once one of the 20 is removed', () => {
    const tags = Array.from({ length: 20 }, (_, n) => `t${n}`);
    expect(addTag(startSession(task({ tags })), 'more')).toEqual({ ok: false, error: expect.stringContaining('20') });
    expect(addTag(removeTag(startSession(task({ tags })), 't3'), 'more').ok).toBe(true);
  });
});

interface Call {
  op: string;
  ref: string;
  arg?: unknown;
  ifMatch?: string | undefined;
}

/**
 * A writer that answers each call with the task one tick later, fails at the call numbers in `failAt`, applies the change
 * someone else made just before the call numbers in `elsewhere`, and refuses a 21st tag as the server does.
 */
function writer(failAt: Record<number, Error> = {}, start = task(), elsewhere: Record<number, Partial<EditedTask>> = {}): { api: EditWriter; calls: Call[] } {
  const calls: Call[] = [];
  let current = start;
  let tick = 0;
  const answer = (change: Partial<EditedTask>): EditedTask => {
    tick += 1;
    current = { ...current, ...change, updated_at: `2026-03-01T10:00:0${tick}.000Z` };
    return current;
  };
  const run = async (call: Call, change: () => Partial<EditedTask>) => {
    calls.push(call);
    current = { ...current, ...elsewhere[calls.length] };
    const error = failAt[calls.length];
    if (error !== undefined) throw error;
    // A PATCH that changes nothing writes nothing, so the task's version stays where it was, as on the server.
    if (call.op === 'PATCH' && Object.keys(call.arg as object).length === 0) return current;
    return answer(change());
  };
  return {
    calls,
    api: {
      patch: (ref, body, ifMatch) => run({ op: 'PATCH', ref, arg: body, ifMatch }, () => ({ title: body.title ?? current.title, description: body.description ?? current.description, external_refs: body.external_refs ?? current.external_refs })),
      addTag: (ref, tag) =>
        run({ op: 'PUT', ref, arg: tag }, () => {
          if (current.tags.length >= 20) throw new InitiativesError(409, 'a task carries at most 20 tags');
          return { tags: [...current.tags, tag].sort() };
        }),
      removeTag: (ref, tag) => run({ op: 'DELETE', ref, arg: tag }, () => ({ tags: current.tags.filter((t) => t !== tag) })),
    },
  };
}

const typedTag = (s: EditSession, tag: string): EditSession => {
  const got = addTag(s, tag);
  if (!got.ok) throw new Error(got.error);
  return got.session;
};

describe('a three-step save', () => {
  const three = () => removeTag(typedTag(edit(startSession(task({ tags: ['alpha', 'old'] })), { title: 'Fresh' }), 'beta'), 'old');

  it('runs the PATCH, then the DELETE, then the PUT, and leaves a clean form', async () => {
    const { api, calls } = writer({}, task({ tags: ['alpha', 'old'] }));
    const result = await runSave(api, 'p-1', three());
    expect(calls.map((c) => `${c.op} ${String(c.arg && typeof c.arg === 'object' ? 'body' : c.arg)}`)).toEqual(['PATCH body', 'DELETE old', 'PUT beta']);
    expect(result.ok).toBe(true);
    expect(result.done).toHaveLength(3);
    expect(isDirty(result.session)).toBe(false);
    expect(result.session.baseTags).toEqual(['alpha', 'beta']);
    expect(result.session.form.title).toBe('Fresh');
    expect(result.session.error).toBe('');
  });

  it('stops at a second step that fails: the PATCH stays saved, the failed and later tag changes stay dirty, and the message is shown', async () => {
    const { api, calls } = writer({ 2: new InitiativesError(500, 'Removing the tag failed (HTTP 500).') }, task({ tags: ['alpha', 'old'] }));
    const result = await runSave(api, 'p-1', three());
    expect(calls.map((c) => c.op)).toEqual(['PATCH', 'DELETE']);
    expect(result.ok).toBe(false);
    expect(result.done.map((s) => s.kind)).toEqual(['patch']);
    expect(result.session.error).toBe('Removing the tag failed (HTTP 500).');
    expect(result.session.conflict).toBe(false);
    expect(dirtyFields(result.session)).toEqual(['tags']);
    expect(result.session.form.title).toBe('Fresh');
    expect(fieldDirty(result.session, 'title')).toBe(false);
    expect(result.session.tags).toEqual(['alpha', 'beta']);
    expect(result.session.etag).toBe('2026-03-01T10:00:01.000Z');
    expect(planSave(result.session)).toEqual({
      ok: true,
      steps: [
        { kind: 'patch', body: {}, ifMatch: '2026-03-01T10:00:01.000Z' },
        { kind: 'tag', step: { kind: 'remove', tag: 'old' } },
        { kind: 'tag', step: { kind: 'add', tag: 'beta' } },
      ],
    });
  });

  it('replaces a tag on a task at the 20-tag limit: the DELETE runs before the PUT, so the server never sees a 21st', async () => {
    const tags = Array.from({ length: 20 }, (_, n) => `t${n}`);
    const { api, calls } = writer({}, task({ tags }));
    const typed = addTag(removeTag(startSession(task({ tags })), 't3'), 'fresh');
    if (!typed.ok) throw new Error(typed.error);
    const result = await runSave(api, 'p-1', typed.session);
    expect(calls.map((c) => `${c.op} ${JSON.stringify(c.arg)}`)).toEqual(['PATCH {}', 'DELETE "t3"', 'PUT "fresh"']);
    expect(result.ok).toBe(true);
    expect(result.session.baseTags).toHaveLength(20);
    expect(result.session.baseTags).toContain('fresh');
    expect(result.session.baseTags).not.toContain('t3');
    expect(isDirty(result.session)).toBe(false);
  });

  it('a tag answer re-bases the fields and their baseline, not only the If-Match', async () => {
    const { api } = writer({}, task(), { 1: { title: 'Renamed elsewhere', description: 'New body' } });
    const result = await runSave(api, 'p-1', typedTag(startSession(task()), 'beta'));
    expect(result.ok).toBe(true);
    expect(result.session.form.title).toBe('Renamed elsewhere');
    expect(result.session.base.title).toBe('Renamed elsewhere');
    expect(result.session.form.description).toBe('New body');
    expect(isDirty(result.session)).toBe(false);
    const next = edit(result.session, { title: 'Mine' });
    expect(planSave(next)).toEqual({ ok: true, steps: [{ kind: 'patch', body: { title: 'Mine' }, ifMatch: result.session.etag }] });
  });

  it('a tag someone else added, seen in an answer, is kept: the form stays clean and no later save deletes it', async () => {
    const { api } = writer({}, task(), { 1: { tags: ['alpha', 'gamma'] } });
    const result = await runSave(api, 'p-1', typedTag(startSession(task()), 'beta'));
    expect(result.session.baseTags).toEqual(['alpha', 'beta', 'gamma']);
    expect(result.session.tags).toEqual(['alpha', 'beta', 'gamma']);
    expect(isDirty(result.session)).toBe(false);
    expect(planSave(result.session)).toEqual({ ok: true, steps: [] });
  });

  it('a tag someone else added, seen in a PATCH answer before a tag step fails, is kept while the unsent changes stay wanted', async () => {
    const { api } = writer({ 2: new InitiativesError(500, 'down') }, task({ tags: ['alpha', 'old'] }), { 1: { tags: ['alpha', 'old', 'gamma'] } });
    const result = await runSave(api, 'p-1', three());
    expect(result.session.baseTags).toEqual(['alpha', 'old', 'gamma']);
    expect(result.session.tags).toEqual(['alpha', 'gamma', 'beta']);
    expect(planSave(result.session)).toEqual({
      ok: true,
      steps: [
        { kind: 'patch', body: {}, ifMatch: '2026-03-01T10:00:01.000Z' },
        { kind: 'tag', step: { kind: 'remove', tag: 'old' } },
        { kind: 'tag', step: { kind: 'add', tag: 'beta' } },
      ],
    });
  });

  it('a failing first step keeps every unsaved field and tag', async () => {
    const { api } = writer({ 1: new InitiativesError(500, 'Saving the task failed (HTTP 500).') });
    const result = await runSave(api, 'p-1', three());
    expect(result.done).toEqual([]);
    expect(dirtyFields(result.session)).toEqual(['title', 'tags']);
  });

  it('adds a complete draft link before saving, and a half-typed one sends nothing', async () => {
    const { api, calls } = writer();
    const ok = await runSave(api, 'p-1', edit(startSession(task()), { linkLabel: 'Docs', linkUrl: 'https://example.com/d' }));
    expect(calls[0]?.arg).toEqual({ external_refs: [{ label: 'Docs', url: 'https://example.com/d' }] });
    expect(ok.session.form.linkLabel).toBe('');
    const bad = await runSave(api, 'p-1', edit(startSession(task()), { linkLabel: 'x' }));
    expect(bad.ok).toBe(false);
    expect(calls).toHaveLength(1);
    expect(bad.session.error).toContain('label and a URL');
  });

  it('a clean form sends nothing and succeeds', async () => {
    const { api, calls } = writer();
    const result = await runSave(api, 'p-1', startSession(task()));
    expect(result.ok).toBe(true);
    expect(calls).toEqual([]);
  });
});

describe('If-Match', () => {
  it('is the updated_at the form was based on, and is re-based from each response', async () => {
    const { api, calls } = writer();
    const first = await runSave(api, 'p-1', edit(startSession(task()), { title: 'One' }));
    expect(calls[0]?.ifMatch).toBe('2026-03-01T10:00:00.000Z');
    expect(first.session.etag).toBe('2026-03-01T10:00:01.000Z');
    const second = await runSave(api, 'p-1', edit(first.session, { title: 'Two' }));
    expect(calls[1]?.ifMatch).toBe('2026-03-01T10:00:01.000Z');
    expect(second.session.etag).toBe('2026-03-01T10:00:02.000Z');
  });
  it('is re-based by a tag answer too, and only the PATCH carries one: a tag-only save sends it on an empty PATCH first', async () => {
    const { api, calls } = writer();
    const s = typedTag(startSession(task()), 'beta');
    const result = await runSave(api, 'p-1', s);
    expect(calls.map((c) => [c.op, c.ifMatch])).toEqual([
      ['PATCH', '2026-03-01T10:00:00.000Z'],
      ['PUT', undefined],
    ]);
    expect(calls[0]?.arg).toEqual({});
    expect(result.session.etag).toBe('2026-03-01T10:00:01.000Z');
  });
  it('stays the old one when the PATCH failed, so a retry is still conditional on what the person saw', async () => {
    const { api } = writer({ 1: new InitiativesError(500, 'down') });
    const result = await runSave(api, 'p-1', edit(startSession(task()), { title: 'One' }));
    expect(result.session.etag).toBe('2026-03-01T10:00:00.000Z');
  });
});

describe('the link PATCH, as the request the server receives', () => {
  const padded = { label: ' PR ', url: ' https://example.com/1 ' };
  const plain = { label: 'PR', url: 'https://example.com/1' };
  const pair = () => task({ external_refs: [padded, plain] });
  const removeAt = (s: EditSession, index: number): EditSession => ({ ...s, form: removeEditLink(s.form, index) });

  it.each([
    ['the first row', 0, [plain]],
    ['the second row', 1, [padded]],
  ])('removing %s of a trim-equivalent pair sends the row that is left, exactly, and re-bases on the returned list', async (_name, index, left) => {
    const { api, calls } = writer({}, pair());
    const result = await runSave(api, 'p-1', removeAt(startSession(pair()), index));
    expect(calls).toHaveLength(1);
    expect(calls[0]?.arg).toEqual({ external_refs: left });
    expect(result.ok).toBe(true);
    expect(result.session.form.links).toEqual(asHeld(left));
    expect(result.session.base.links).toEqual(asHeld(left));
    expect(isDirty(result.session)).toBe(false);
  });
  it('removing a stored row and adding a padded new link sends the survivors exactly and the new one trimmed, in the edited order', async () => {
    const start = task({ external_refs: [padded, { label: 'Docs', url: 'https://example.com/d' }] });
    const { api, calls } = writer({}, start);
    const s = edit(removeAt(startSession(start), 0), { linkLabel: '  New  ', linkUrl: ' https://example.com/n ' });
    const result = await runSave(api, 'p-1', s);
    const sent = [{ label: 'Docs', url: 'https://example.com/d' }, { label: 'New', url: 'https://example.com/n' }];
    expect(calls[0]?.arg).toEqual({ external_refs: sent });
    expect(result.session.form.links).toEqual(asHeld(sent));
  });
  it('a duplicate of a padded row typed anew is sent trimmed, and the stored padded row keeps its text', async () => {
    const start = task({ external_refs: [padded] });
    const { api, calls } = writer({}, start);
    const result = await runSave(api, 'p-1', edit(startSession(start), { linkLabel: 'PR', linkUrl: 'https://example.com/1' }));
    expect(calls[0]?.arg).toEqual({ external_refs: [padded, plain] });
    expect(result.session.form.links).toEqual(asHeld([padded, plain]));
  });
  it('a clean save sends no request', async () => {
    const { api, calls } = writer({}, pair());
    const result = await runSave(api, 'p-1', startSession(pair()));
    expect(calls).toEqual([]);
    expect(result.ok).toBe(true);
  });
  it('a title-only PATCH omits external_refs, whatever blanks the stored links carry', async () => {
    const { api, calls } = writer({}, pair());
    const result = await runSave(api, 'p-1', edit(startSession(pair()), { title: 'New' }));
    expect(calls).toHaveLength(1);
    expect(calls[0]?.arg).toEqual({ title: 'New' });
    expect(result.session.form.links).toEqual(asHeld([padded, plain]));
  });
  it('removing every link sends an empty list', async () => {
    const { api, calls } = writer({}, pair());
    const result = await runSave(api, 'p-1', removeAt(removeAt(startSession(pair()), 0), 0));
    expect(calls[0]?.arg).toEqual({ external_refs: [] });
    expect(result.session.form.links).toEqual(asHeld([]));
  });
});

describe('the link PATCH through TasksApi, as fetch sends it', () => {
  type Ref = { label: string; url: string };
  const manual = (label: string): Ref => ({ label, url: 'https://example.com/manual' });
  /** A TasksApi whose fetch records each request and answers with the task holding `answer(sent)` as its links. */
  function wire(start: EditedTask, answer: (sent: Ref[]) => Ref[] = (sent) => sent) {
    const sent: { method: string; body: Record<string, unknown> }[] = [];
    const fetch = vi.fn(async (_url: string, init?: RequestInit) => {
      const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
      sent.push({ method: String(init?.method), body });
      const refs = body.external_refs === undefined ? start.external_refs : answer(body.external_refs as Ref[]);
      const now = { ...start, ...body, external_refs: refs, updated_at: '2026-03-01T10:00:09.000Z' };
      return new Response(JSON.stringify(now), { status: 200, headers: { 'Content-Type': 'application/json' } });
    });
    const browser = { fetch, assign: vi.fn(), pathname: '/', setHash: vi.fn() } as unknown as Browser;
    return { api: new TasksApi(browser, () => 'csrf-1') as unknown as EditWriter, sent };
  }
  const retype = (s: EditSession, link: Ref): EditSession => ({ ...s, form: addEditLink({ ...s.form, linkLabel: link.label, linkUrl: link.url }) });
  const removeAt = (s: EditSession, index: number): EditSession => ({ ...s, form: removeEditLink(s.form, index) });

  it('removing the first of a trim-equivalent pair and typing it anew at the end sends the new order, exactly', async () => {
    const start = task({ external_refs: [manual('Manual'), manual(' Manual ')] });
    const { api, sent } = wire(start);
    const result = await runSave(api, 'p-1', retype(removeAt(startSession(start), 0), manual('Manual')));
    expect(sent).toEqual([{ method: 'PATCH', body: { external_refs: [manual(' Manual '), manual('Manual')] } }]);
    expect(result.session.base.links).toEqual(asHeld([manual(' Manual '), manual('Manual')]));
    expect(isDirty(result.session)).toBe(false);
  });
  it('swapping two links that differ only in blanks is a change and is sent in the swapped order', async () => {
    const start = task({ external_refs: [manual(' Manual '), manual('Manual')] });
    const { api, sent } = wire(start);
    const s = startSession(start);
    const swapped = edit(s, { links: [s.form.links[1]!, s.form.links[0]!] });
    expect(fieldDirty(swapped, 'links')).toBe(true);
    await runSave(api, 'p-1', swapped);
    expect(sent.map((r) => r.body)).toEqual([{ external_refs: [manual('Manual'), manual(' Manual ')] }]);
  });
  it('typing anew, padded, the padded row just removed sends it trimmed, since the task no longer holds it', async () => {
    const start = task({ external_refs: [manual(' Manual ')] });
    const { api, sent } = wire(start);
    const s = retype(removeAt(startSession(start), 0), manual('  Manual  '));
    expect(fieldDirty(s, 'links')).toBe(true);
    await runSave(api, 'p-1', s);
    expect(sent.map((r) => r.body)).toEqual([{ external_refs: [manual('Manual')] }]);
  });
  it('removing a row and typing the very same text back in its place at the end of a one-row list sends nothing', async () => {
    const start = task({ external_refs: [manual('Manual')] });
    const { api, sent } = wire(start);
    const s = retype(removeAt(startSession(start), 0), manual(' Manual '));
    expect(fieldDirty(s, 'links')).toBe(false);
    const result = await runSave(api, 'p-1', s);
    expect(sent).toEqual([]);
    expect(result.ok).toBe(true);
  });
  it('a clean save of padded links sends no request, and a title-only save omits external_refs', async () => {
    const start = task({ external_refs: [manual(' Manual '), manual('Manual')] });
    const clean = wire(start);
    expect((await runSave(clean.api, 'p-1', startSession(start))).ok).toBe(true);
    expect(clean.sent).toEqual([]);
    const titled = wire(start);
    const result = await runSave(titled.api, 'p-1', edit(startSession(start), { title: 'New' }));
    expect(titled.sent).toEqual([{ method: 'PATCH', body: { title: 'New' } }]);
    expect(result.session.form.links).toEqual(asHeld([manual(' Manual '), manual('Manual')]));
  });
  /** The session with row `index` edited in place, as the inline inputs do. */
  const inline = (s: EditSession, index: number, change: Partial<Ref>): EditSession => ({
    ...s,
    form: { ...s.form, links: s.form.links.map((row, n) => (n === index ? { ...row, ...change } : row)) },
  });
  const guide = { label: ' Guide ', url: 'https://example.com/g' };
  const docs = { label: 'Docs', url: 'https://example.com/d' };

  it.each([
    ['in the removed row\'s place', [guide], []],
    ['at the end', [guide, docs], [docs]],
  ])('a new row edited to a removed stored row\'s exact text is sent trimmed when it lands %s', async (_where, stored, kept) => {
    const start = task({ external_refs: stored });
    const { api, sent } = wire(start);
    const added = retype(removeAt(startSession(start), 0), { label: 'New guide', url: guide.url });
    const s = inline(added, added.form.links.length - 1, { label: ' Guide ' });
    expect(fieldDirty(s, 'links')).toBe(true);
    const result = await runSave(api, 'p-1', s);
    expect(sent).toEqual([{ method: 'PATCH', body: { external_refs: [...kept, { label: 'Guide', url: guide.url }] } }]);
    expect(result.session.base.links).toEqual(asHeld([...kept, { label: 'Guide', url: guide.url }]));
  });
  it('a surviving stored row edited to the text of the removed one is an edited row, sent trimmed', async () => {
    const url = 'https://example.com/same';
    const start = task({ external_refs: [{ label: ' A ', url }, { label: ' B ', url }] });
    const { api, sent } = wire(start);
    const s = inline(removeAt(startSession(start), 0), 0, { label: ' A ' });
    await runSave(api, 'p-1', s);
    expect(sent.map((r) => r.body)).toEqual([{ external_refs: [{ label: 'A', url }] }]);
  });
  it('two stored rows whose texts are swapped by inline edits are both edited rows, sent trimmed in place', async () => {
    const url = 'https://example.com/same';
    const start = task({ external_refs: [{ label: ' A ', url }, { label: ' B ', url }] });
    const { api, sent } = wire(start);
    const s = inline(inline(startSession(start), 0, { label: ' B ' }), 1, { label: ' A ' });
    expect(fieldDirty(s, 'links')).toBe(true);
    await runSave(api, 'p-1', s);
    expect(sent.map((r) => r.body)).toEqual([{ external_refs: [{ label: 'B', url }, { label: 'A', url }] }]);
  });
  it('a stored row edited and edited back to its exact text is untouched, and the save sends nothing', async () => {
    const start = task({ external_refs: [guide, docs] });
    const { api, sent } = wire(start);
    const s = inline(inline(startSession(start), 0, { label: 'Other' }), 0, { label: ' Guide ' });
    expect(fieldDirty(s, 'links')).toBe(false);
    expect((await runSave(api, 'p-1', s)).ok).toBe(true);
    expect(sent).toEqual([]);
  });
  it('re-bases the form on the list the server answered with, not the list it sent', async () => {
    const start = task({ external_refs: [manual('Manual')] });
    const stored = [manual('Manual'), { label: 'Docs', url: 'https://example.com/d' }, { label: 'Other', url: 'https://example.com/o' }];
    const { api } = wire(start, () => stored);
    const result = await runSave(api, 'p-1', retype(startSession(start), { label: 'Docs', url: 'https://example.com/d' }));
    expect(result.session.base.links).toEqual(asHeld(stored));
    expect(result.session.form.links).toEqual(asHeld(stored));
    expect(isDirty(result.session)).toBe(false);
  });
});

describe('409 handling', () => {
  const stale = new InitiativesError(409, 'task p-1 changed since you read it');
  it('a stale If-Match shows the conflict and keeps every edit', async () => {
    const { api } = writer({ 1: stale });
    const start = typedTag(edit(startSession(task()), { title: 'Mine' }), 'beta');
    const result = await runSave(api, 'p-1', start);
    expect(result.ok).toBe(false);
    expect(result.session.conflict).toBe(true);
    expect(result.session.error).toBe(CONFLICT_MESSAGE);
    expect(dirtyFields(result.session)).toEqual(['title', 'tags']);
  });
  it('another 409, such as a closed task, is a plain error and not the conflict', async () => {
    const closed = new InitiativesError(409, 'task p-1 is closed');
    expect(isConflict(closed)).toBe(false);
    expect(isConflict(stale)).toBe(true);
    expect(isConflict(new InitiativesError(500, 'changed since you read it'))).toBe(false);
    expect(isConflict(null)).toBe(false);
    const { api } = writer({ 1: closed });
    const result = await runSave(api, 'p-1', edit(startSession(task()), { title: 'Mine' }));
    expect(result.session.conflict).toBe(false);
    expect(result.session.error).toBe('task p-1 is closed');
  });
  it('a 409 on a tag step is a plain error, not the conflict', async () => {
    const { api } = writer({ 2: stale });
    const result = await runSave(api, 'p-1', typedTag(startSession(task()), 'beta'));
    expect(result.session.conflict).toBe(false);
    expect(result.session.error).toBe('task p-1 changed since you read it');
  });
  it('a stale tag-only save stops at the empty PATCH: no tag request is made, the tag edits stay, and the conflict shows', async () => {
    const { api, calls } = writer({ 1: stale }, task({ tags: ['alpha', 'old'] }));
    const start = removeTag(typedTag(startSession(task({ tags: ['alpha', 'old'] })), 'beta'), 'old');
    const result = await runSave(api, 'p-1', start);
    expect(calls.map((c) => c.op)).toEqual(['PATCH']);
    expect(calls[0]?.arg).toEqual({});
    expect(result.ok).toBe(false);
    expect(result.done).toEqual([]);
    expect(result.session.conflict).toBe(true);
    expect(result.session.error).toBe(CONFLICT_MESSAGE);
    expect(result.session.tags).toEqual(['alpha', 'beta']);
    expect(dirtyFields(result.session)).toEqual(['tags']);
    expect(result.session.etag).toBe(start.etag);
  });
  it('a stale save of a single tag remove stops before the DELETE', async () => {
    const { api, calls } = writer({ 1: stale }, task({ tags: ['alpha', 'beta'] }));
    const result = await runSave(api, 'p-1', removeTag(startSession(task({ tags: ['alpha', 'beta'] })), 'beta'));
    expect(calls.map((c) => c.op)).toEqual(['PATCH']);
    expect(result.session.conflict).toBe(true);
    expect(result.session.tags).toEqual(['alpha']);
  });
  it('a stale save of fields and tags stops at the PATCH and sends no tag request', async () => {
    const { api, calls } = writer({ 1: stale });
    const result = await runSave(api, 'p-1', typedTag(edit(startSession(task()), { title: 'Mine' }), 'beta'));
    expect(calls.map((c) => c.op)).toEqual(['PATCH']);
    expect(calls[0]?.arg).toEqual({ title: 'Mine' });
    expect(result.session.conflict).toBe(true);
  });
  it('a matching tag-only save sends the empty PATCH, then the removes, then the adds, in that order', async () => {
    const { api, calls } = writer({}, task({ tags: ['alpha', 'old'] }));
    const start = typedTag(removeTag(typedTag(startSession(task({ tags: ['alpha', 'old'] })), 'beta'), 'old'), 'gamma');
    const result = await runSave(api, 'p-1', start);
    expect(calls.map((c) => `${c.op} ${JSON.stringify(c.arg)}`)).toEqual(['PATCH {}', 'DELETE "old"', 'PUT "beta"', 'PUT "gamma"']);
    expect(result.ok).toBe(true);
    expect(result.session.baseTags).toEqual(['alpha', 'beta', 'gamma']);
    expect(isDirty(result.session)).toBe(false);
  });
  it('a tag added and removed again, and an untouched form, write nothing at all, not even an empty PATCH', async () => {
    const { api, calls } = writer();
    const gone = removeTag(typedTag(startSession(task()), 'beta'), 'beta');
    expect((await runSave(api, 'p-1', gone)).ok).toBe(true);
    expect((await runSave(api, 'p-1', startSession(task()))).ok).toBe(true);
    expect(calls).toEqual([]);
  });
  it('Reload replaces the form with the task as it is now and drops the edits', () => {
    const mine = edit(startSession(task()), { title: 'Mine' });
    const fresh = reloadSession(task({ title: 'Theirs', updated_at: '2026-03-01T11:00:00.000Z', tags: ['alpha', 'zeta'] }));
    expect(mine.form.title).toBe('Mine');
    expect(fresh.form.title).toBe('Theirs');
    expect(fresh.etag).toBe('2026-03-01T11:00:00.000Z');
    expect(fresh.tags).toEqual(['alpha', 'zeta']);
    expect(fresh.conflict).toBe(false);
    expect(isDirty(fresh)).toBe(false);
  });
  it('a stream event on a clean form refreshes it silently, and on a dirty form only shows the banner', () => {
    const changed = task({ title: 'Elsewhere', updated_at: '2026-03-01T11:00:00.000Z' });
    const clean = onTaskChanged(startSession(task()), changed);
    expect(clean.form.title).toBe('Elsewhere');
    expect(clean.conflict).toBe(false);
    const dirty = edit(startSession(task()), { title: 'Mine' });
    const banner = onTaskChanged(dirty, changed);
    expect(banner.conflict).toBe(true);
    expect(banner.error).toBe(CONFLICT_MESSAGE);
    expect(banner.form.title).toBe('Mine');
    expect(banner.etag).toBe('2026-03-01T10:00:00.000Z');
  });
  it('a tag typed and not yet added makes a stream event show the banner and replace nothing', () => {
    const changed = task({ title: 'Elsewhere', updated_at: '2026-03-01T11:00:00.000Z' });
    const s = startSession(task());
    const banner = onTaskChanged(s, changed, 'typed');
    expect(banner.conflict).toBe(true);
    expect(banner.error).toBe(CONFLICT_MESSAGE);
    expect(banner.form.title).toBe(s.form.title);
    expect(banner.etag).toBe(s.etag);
    // Blank typed text is nothing unsaved: the clean form takes the task.
    expect(onTaskChanged(s, changed, '   ').form.title).toBe('Elsewhere');
    expect(onTaskChanged(s, changed, '   ').conflict).toBe(false);
  });
  it('the form holds the dialog while it has something unsaved or shows the banner, and not while clean', () => {
    const clean = startSession(task());
    expect(holdsDialog(clean)).toBe(false);
    expect(holdsDialog(clean, ' ')).toBe(false);
    expect(holdsDialog(clean, 'typed')).toBe(true);
    expect(holdsDialog(edit(clean, { title: 'Mine' }))).toBe(true);
    expect(holdsDialog({ ...clean, conflict: true })).toBe(true);
  });
  it('the dialog shows the live view while free, and the view from when the hold began while held, with live note bodies', () => {
    const first = { title: 'Before', bodies: { 'N-1': 'one' } as Record<string, string> };
    const later = { title: 'After', bodies: { 'N-1': 'one', 'N-2': 'two' } as Record<string, string> };
    expect(dialogView(false, undefined, later)).toEqual({ shown: later, held: undefined });
    expect(dialogView(false, first, later)).toEqual({ shown: later, held: undefined });
    const begun = dialogView(true, undefined, first);
    expect(begun.held).toBe(first);
    expect(begun.shown).toEqual(first);
    const kept = dialogView(true, begun.held, later);
    expect(kept.held).toBe(first);
    expect(kept.shown).toEqual({ title: 'Before', bodies: later.bodies });
  });
  it('a stream event that is the form\'s own last answer changes nothing', () => {
    const s = edit(startSession(task()), { title: 'Mine' });
    expect(onTaskChanged(s, task())).toBe(s);
  });
  it('a read older than the form\'s own last answer changes nothing, clean or dirty', () => {
    const older = task({ title: 'Stale', updated_at: '2026-03-01T09:59:59.999Z' });
    const clean = startSession(task());
    expect(onTaskChanged(clean, older)).toBe(clean);
    const dirty = edit(startSession(task()), { title: 'Mine' });
    expect(onTaskChanged(dirty, older)).toBe(dirty);
  });
  it('a read one millisecond later is a change', () => {
    const later = task({ title: 'Later', updated_at: '2026-03-01T10:00:00.001Z' });
    expect(onTaskChanged(startSession(task()), later).form.title).toBe('Later');
    expect(onTaskChanged(edit(startSession(task()), { title: 'Mine' }), later).conflict).toBe(true);
  });
  it('a timestamp that does not parse is a change when it differs from the form\'s', () => {
    const odd = task({ title: 'Odd', updated_at: 'not a time' });
    expect(onTaskChanged(startSession(task()), odd).form.title).toBe('Odd');
    const same = startSession(odd);
    expect(onTaskChanged(same, odd)).toBe(same);
  });
  it('a dirty form that shows the banner keeps the banner and every edit through a second event', () => {
    const first = onTaskChanged(edit(startSession(task()), { title: 'Mine' }), task({ updated_at: '2026-03-01T11:00:00.000Z' }));
    const second = onTaskChanged(first, task({ title: 'Again', updated_at: '2026-03-01T12:00:00.000Z' }));
    expect(second.conflict).toBe(true);
    expect(second.form.title).toBe('Mine');
    expect(second.etag).toBe('2026-03-01T10:00:00.000Z');
  });
  it('Reload reads the task and replaces the form, the banner and the tags', async () => {
    const banner = onTaskChanged(edit(startSession(task()), { title: 'Mine' }), task({ updated_at: '2026-03-01T11:00:00.000Z' }));
    const get = vi.fn().mockResolvedValue(task({ title: 'Theirs', updated_at: '2026-03-01T11:00:00.000Z', tags: ['zeta'] }));
    const fresh = await reload({ get }, 'p-1', banner);
    expect(get).toHaveBeenCalledWith('p-1');
    expect(fresh.form.title).toBe('Theirs');
    expect(fresh.tags).toEqual(['zeta']);
    expect(fresh.etag).toBe('2026-03-01T11:00:00.000Z');
    expect(fresh.conflict).toBe(false);
    expect(fresh.error).toBe('');
  });
  it('a Reload that cannot read keeps the form and the banner and says why', async () => {
    const banner = onTaskChanged(edit(startSession(task()), { title: 'Mine' }), task({ updated_at: '2026-03-01T11:00:00.000Z' }));
    const kept = await reload({ get: () => Promise.reject(new InitiativesError(500, 'boom')) }, 'p-1', banner);
    expect(kept.conflict).toBe(true);
    expect(kept.form.title).toBe('Mine');
    expect(kept.error).toBe('boom');
    expect(shownError(kept)).toBe('boom');
  });
  it('the conflict message is shown once, in the banner, and any other message in the error line', () => {
    const banner = onTaskChanged(edit(startSession(task()), { title: 'Mine' }), task({ updated_at: '2026-03-01T11:00:00.000Z' }));
    expect(shownError(banner)).toBe('');
    expect(shownError({ ...startSession(task()), error: CONFLICT_MESSAGE })).toBe(CONFLICT_MESSAGE);
    expect(shownError({ ...startSession(task()), error: 'nope' })).toBe('nope');
  });
});

describe('read-only states', () => {
  it('a closed task and a task of a closed initiative give a reason, an open one none', () => {
    expect(readOnlyReason({ status: 'closed' }, false)).toContain('closed');
    expect(readOnlyReason({ status: 'open' }, true)).toContain('initiative');
    expect(readOnlyReason({ status: 'done' }, true)).toContain('initiative');
    expect(readOnlyReason({ status: 'open' }, false)).toBe('');
    expect(readOnlyReason({ status: 'done' }, false)).toBe('');
  });
  it('closed over a closed initiative names the task first', () => {
    expect(readOnlyReason({ status: 'closed' }, true)).toContain('This task is closed');
  });
  it('disables Apply and Save and close when read-only, saving or clean, and never Cancel', () => {
    const dirty = edit(startSession(task()), { title: 'x' });
    expect(buttonStates(dirty, false, '')).toEqual({ apply: true, saveAndClose: true, cancel: true });
    expect(buttonStates(dirty, true, '')).toEqual({ apply: false, saveAndClose: false, cancel: true });
    expect(buttonStates(dirty, false, 'closed')).toEqual({ apply: false, saveAndClose: false, cancel: true });
    expect(buttonStates(startSession(task()), false, '')).toEqual({ apply: false, saveAndClose: false, cancel: true });
  });
  it('closes at once when read-only or clean, and asks to discard when dirty', () => {
    const dirty = edit(startSession(task()), { title: 'x' });
    expect(closeAction(dirty, '')).toBe('confirm');
    expect(closeAction(dirty, 'closed')).toBe('close');
    expect(closeAction(startSession(task()), '')).toBe('close');
  });
  it('counts a tag typed and not yet added as unsaved, but a blank one not', () => {
    const clean = startSession(task());
    expect(hasUnsaved(clean)).toBe(false);
    expect(hasUnsaved(clean, '   ')).toBe(false);
    expect(hasUnsaved(clean, 'urgent')).toBe(true);
    expect(buttonStates(clean, false, '', 'urgent')).toEqual({ apply: true, saveAndClose: true, cancel: true });
    expect(buttonStates(clean, false, '', ' ')).toEqual({ apply: false, saveAndClose: false, cancel: true });
    expect(buttonStates(clean, false, 'closed', 'urgent').apply).toBe(false);
    expect(closeAction(clean, '', 'urgent')).toBe('confirm');
    expect(closeAction(clean, 'closed', 'urgent')).toBe('close');
  });
});

describe('the tag field as a save takes it', () => {
  it('blank text adds nothing and is no refusal, so a refusal of text since cleared does not stop the save', () => {
    const dirty = edit(startSession(task()), { title: 'x' });
    expect(addTag(dirty, 'Bad Tag!').ok).toBe(false);
    for (const blank of ['', '   ']) {
      const taken = takeTypedTag(dirty, blank);
      expect(taken).toEqual({ ok: true, session: dirty });
    }
    const plan = planSave(dirty);
    expect(plan.ok && plan.steps.map((step) => step.kind)).toEqual(['patch']);
  });
  it('text is typed into the form, and a refusal carries the grammar message and changes nothing', () => {
    const s = startSession(task());
    const taken = takeTypedTag(s, ' Urgent ');
    expect(taken.ok && taken.session.tags).toEqual([...s.tags, 'urgent']);
    const refused = takeTypedTag(s, 'Bad Tag!');
    expect(refused.ok).toBe(false);
    expect(!refused.ok && refused.error).toContain('lowercase letters');
  });
});

describe('the fields while a save is in flight', () => {
  it('are locked while saving and on a read-only task, and open otherwise', () => {
    expect(fieldsLocked(false, '')).toBe(false);
    expect(fieldsLocked(true, '')).toBe(true);
    expect(fieldsLocked(false, 'closed')).toBe(true);
    expect(fieldsLocked(true, 'closed')).toBe(true);
  });
});

describe('initiativeClosed', () => {
  it.each([
    ['closed', true],
    ['open', false],
  ])('an initiative that is %s answers %s', async (status, closed) => {
    const get = vi.fn().mockResolvedValue({ status });
    expect(await initiativeClosed({ get }, 'aa')).toBe(closed);
    expect(get).toHaveBeenCalledWith('aa');
  });

  it('leaves the task editable when the initiative cannot be read, so the server decides', async () => {
    expect(await initiativeClosed({ get: vi.fn().mockRejectedValue(new InitiativesError(500, 'down')) }, 'aa')).toBe(false);
  });
});
