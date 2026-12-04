// The task dialog's form model (PRD R9), with no DOM: which fields are dirty, the patch of the changed ones, the plan of tag
// adds and removes, the save sequence (one PATCH with If-Match, also for a tag-only edit, then one DELETE or PUT per tag change, removes first), what each
// response or failure leaves in the form, the conflict banner and when the form is read-only. The component only draws.
import { errorText } from './fetches';
import { addEditLink, linksChanged, toTaskEditForm, toTaskPatch, type TaskEditForm } from './taskEdit';
import { normalizeTag, planAdd } from './taskTags';
import type { TaskDetail, TaskPatch } from './tasks';

/** What the form edits, one name per field the dialog shows. */
export type EditField = 'title' | 'description' | 'plannedStart' | 'plannedEnd' | 'links' | 'cadence' | 'nextCheck' | 'tags';

/** The task as the dialog needs it to start and to re-base. */
export type EditedTask = Pick<TaskDetail, 'title' | 'description' | 'kind' | 'status' | 'updated_at' | 'tags'> &
  Partial<Pick<TaskDetail, 'planned_start' | 'planned_end' | 'cadence_seconds' | 'next_check_at' | 'external_refs'>>;

/** The form and everything a save needs to know about the task the form is based on. */
export interface EditSession {
  kind: 'work' | 'watch';
  /** The form as of the last answer of the server. */
  base: TaskEditForm;
  /** The form as it stands. */
  form: TaskEditForm;
  /** The task's own tags as of the last answer. */
  baseTags: string[];
  /** The own tags the person wants, in the order they were typed. */
  tags: string[];
  /** The `updated_at` of the last answer: what the next PATCH sends as `If-Match`. */
  etag: string;
  /** Set when a 409 from `If-Match`, or a stream event on a dirty form, says the task changed under the form. */
  conflict: boolean;
  /** The message of the last step that failed, empty when none did. */
  error: string;
}

/** The form for a task as it is now. */
export function startSession(task: EditedTask): EditSession {
  const base = toTaskEditForm(task);
  return { kind: task.kind, base, form: toTaskEditForm(task), baseTags: [...task.tags], tags: [...task.tags], etag: task.updated_at, conflict: false, error: '' };
}

const trimmed = (text: string) => text.trim();

const textField = (name: 'title' | 'description') => (s: EditSession) => trimmed(s.form[name]) !== trimmed(s.base[name]);
const dayField = (name: 'plannedStart' | 'plannedEnd') => (s: EditSession) => trimmed(s.form[name]) !== s.base[name];

/** Per field, whether it differs from the last answer, by the same comparison the patch makes (blanks around text are no change; the links compare the list that would be sent). */
const DIRTY: Record<EditField, (session: EditSession) => boolean> = {
  title: textField('title'),
  description: textField('description'),
  plannedStart: dayField('plannedStart'),
  plannedEnd: dayField('plannedEnd'),
  cadence: (s) => s.kind === 'watch' && trimmed(s.form.cadence) !== trimmed(s.base.cadence),
  nextCheck: (s) => s.kind === 'watch' && trimmed(s.form.nextCheck) !== s.base.nextCheck,
  links: (s) => linksChanged(s.form, s.base.links),
  tags: (s) => tagSteps(s.baseTags, s.tags).length > 0,
};

export function fieldDirty(session: EditSession, field: EditField): boolean {
  return DIRTY[field](session);
}

const FIELDS: readonly EditField[] = ['title', 'description', 'plannedStart', 'plannedEnd', 'cadence', 'nextCheck', 'links', 'tags'];

/** The fields that differ from the last answer, in the order the dialog shows them. */
export function dirtyFields(session: EditSession): EditField[] {
  return FIELDS.filter((field) => fieldDirty(session, field));
}

export function isDirty(session: EditSession): boolean {
  return dirtyFields(session).length > 0;
}

/** One request of the tag part of a save. */
export interface TagStep {
  kind: 'add' | 'remove';
  tag: string;
}

/**
 * The tag requests that turn the tags `had` into `wanted`: removes in the order held, then adds in the order typed. Removes go
 * first so that replacing a tag on a task at the 20-tag limit never asks the server for a 21st. A tag added and removed again
 * makes none.
 */
export function tagSteps(had: readonly string[], wanted: readonly string[]): TagStep[] {
  const removes = had.filter((tag) => !wanted.includes(tag)).map((tag): TagStep => ({ kind: 'remove', tag }));
  const adds = wanted.filter((tag) => !had.includes(tag)).map((tag): TagStep => ({ kind: 'add', tag }));
  return [...removes, ...adds];
}

/**
 * The tags the person wants, re-based on the tags an answer says the task has: the answer's tags without those the person
 * still means to remove, then those the person still means to add. A tag someone else added is kept, so no save removes it
 * unasked; a tag change not yet saved stays wanted.
 */
export function rebaseTags(answer: readonly string[], pending: readonly TagStep[]): string[] {
  const removing = pending.filter((step) => step.kind === 'remove').map((step) => step.tag);
  const adding = pending.filter((step) => step.kind === 'add' && !answer.includes(step.tag)).map((step) => step.tag);
  return [...answer.filter((tag) => !removing.includes(tag)), ...adding];
}

export type TagEdit = { ok: true; session: EditSession } | { ok: false; error: string };

/** Types a tag into the form: trimmed and lowercased, checked against the SPEC 4.2 grammar; a tag already wanted changes nothing. Nothing is sent. */
export function addTag(session: EditSession, text: string): TagEdit {
  const plan = planAdd(session.tags, text);
  if (plan.kind === 'invalid') return { ok: false, error: plan.message };
  if (plan.kind === 'duplicate') return { ok: true, session };
  return { ok: true, session: { ...session, tags: [...session.tags, plan.tag], error: '' } };
}

/**
 * The tag field's text as a save takes it, before anything is sent: blank text adds nothing and leaves no refusal (a refusal of
 * text since cleared no longer stands), any other text is typed into the form as `addTag` does, and a refusal stops the save.
 */
export function takeTypedTag(session: EditSession, typedTag: string): TagEdit {
  return typedTag.trim() === '' ? { ok: true, session } : addTag(session, typedTag);
}

/** Takes a tag out of the wanted tags (a tag typed and not yet saved just goes). Nothing is sent. */
export function removeTag(session: EditSession, tag: string): EditSession {
  const gone = normalizeTag(tag);
  return { ...session, tags: session.tags.filter((own) => own !== gone) };
}

/** What a save sends. */
export type SaveStep = { kind: 'patch'; body: TaskPatch; ifMatch: string } | { kind: 'tag'; step: TagStep };

export type SavePlan = { ok: true; steps: SaveStep[] } | { ok: false; error: string };

/**
 * The steps a save runs. A save with anything to write begins with one PATCH carrying `If-Match`, the version the form is
 * based on, whose body holds only the changed fields (an empty object for a tag-only edit, which the server checks and
 * answers without writing); the tag steps follow it. The PATCH goes first so a stale form is refused before any tag is written.
 * A clean form plans nothing. A form that cannot be sent is an error and no step.
 */
export function planSave(session: EditSession): SavePlan {
  const patch = toTaskPatch(session.form, session.base, session.kind);
  if (!patch.ok) return patch;
  const tags = tagSteps(session.baseTags, session.tags).map((step): SaveStep => ({ kind: 'tag', step }));
  if (Object.keys(patch.body).length === 0 && tags.length === 0) return { ok: true, steps: [] };
  return { ok: true, steps: [{ kind: 'patch', body: patch.body, ifMatch: session.etag }, ...tags] };
}

/** The requests a save makes. */
export interface EditWriter {
  patch(ref: string, body: TaskPatch, ifMatch?: string): Promise<EditedTask>;
  addTag(ref: string, tag: string): Promise<EditedTask>;
  removeTag(ref: string, tag: string): Promise<EditedTask>;
}

export const CONFLICT_MESSAGE = 'This task changed since you opened it.';
export const RELOAD_NOTE = 'Reload reads the task again and replaces the form: your edits are lost.';

/**
 * The session an answer leaves: every answer is the whole task, so the fields, their baseline, the tags and the If-Match all
 * become the answer's. The fields hold nothing unsaved by then (the PATCH, which runs first, sent every changed field), and
 * the tags keep the changes still to be sent (`pending`).
 */
function answered(session: EditSession, task: EditedTask, pending: readonly TagStep[]): EditSession {
  const form = toTaskEditForm(task);
  return { ...session, base: form, form: toTaskEditForm(task), baseTags: [...task.tags], tags: rebaseTags(task.tags, pending), etag: task.updated_at, error: '' };
}

const tagPart = (steps: readonly SaveStep[]): TagStep[] => steps.flatMap((step) => (step.kind === 'tag' ? [step.step] : []));

/** Whether a failure is the 409 of `If-Match`, as opposed to another 409 such as a closed task. */
export function isConflict(error: unknown): boolean {
  const status = (error as { status?: unknown } | null)?.status;
  return status === 409 && errorText(error).includes('changed since you read it');
}

function failed(session: EditSession, step: SaveStep, error: unknown): EditSession {
  if (step.kind === 'patch' && isConflict(error)) return { ...session, conflict: true, error: CONFLICT_MESSAGE };
  return { ...session, error: errorText(error) };
}

async function send(api: EditWriter, ref: string, step: SaveStep): Promise<EditedTask> {
  if (step.kind === 'patch') return api.patch(ref, step.body, step.ifMatch);
  return step.step.kind === 'add' ? api.addTag(ref, step.step.tag) : api.removeTag(ref, step.step.tag);
}

/** What a save came to: the session it leaves, and whether every step succeeded (Save and close closes only then). */
export interface SaveResult {
  ok: boolean;
  session: EditSession;
  /** The steps that ran and succeeded, in order. */
  done: SaveStep[];
}

/**
 * Runs a save: a draft link is added first, then the steps in order, each answer re-basing the session (the fields and tags
 * become the answer's, and the If-Match of the next request is its `updated_at`). The first failure stops the sequence: the
 * steps that succeeded stay, the fields and tag changes not yet saved stay in the form, and the failing step's message (or
 * the conflict) is in the session.
 */
export async function runSave(api: EditWriter, ref: string, start: EditSession): Promise<SaveResult> {
  let session: EditSession = { ...start, form: addEditLink(start.form), error: '', conflict: false };
  const plan = planSave(session);
  if (!plan.ok) return { ok: false, session: { ...session, error: plan.error }, done: [] };
  const done: SaveStep[] = [];
  for (const [index, step] of plan.steps.entries()) {
    let task: EditedTask;
    try {
      task = await send(api, ref, step);
    } catch (e) {
      return { ok: false, session: failed(session, step, e), done };
    }
    session = answered(session, task, tagPart(plan.steps.slice(index + 1)));
    done.push(step);
  }
  return { ok: true, session, done };
}

/** The form after Reload: the task as the server has it now, every edit gone. */
export function reloadSession(task: EditedTask): EditSession {
  return startSession(task);
}

/** The one read Reload makes. */
export interface EditReader {
  get(ref: string): Promise<EditedTask>;
}

/** Reload: reads the task again and replaces the form (every edit is lost, the banner goes). A failed read keeps the form and the banner and says why. */
export async function reload(api: EditReader, ref: string, session: EditSession): Promise<EditSession> {
  try {
    return reloadSession(await api.get(ref));
  } catch (e) {
    return { ...session, error: errorText(e) };
  }
}

/** The message the form shows above its fields: the conflict has its own banner, so its message is not shown twice. */
export function shownError(session: EditSession): string {
  return session.conflict && session.error === CONFLICT_MESSAGE ? '' : session.error;
}

/** Whether `seen` is a later state of the task than the `etag` the form is based on (a read that began before the form's own last answer is not). */
function isNewer(seen: string, etag: string): boolean {
  const [a, b] = [Date.parse(seen), Date.parse(etag)];
  return Number.isNaN(a) || Number.isNaN(b) ? seen !== etag : a > b;
}

/**
 * What a read of the open task does when it is a later state than the form's: a clean form takes the task silently (no banner),
 * one holding something unsaved (a changed field or tag, or a tag typed and not yet added) only shows the conflict banner and
 * changes nothing else. The same task as the form's own last answer, or an older read, changes nothing.
 */
export function onTaskChanged(session: EditSession, task: EditedTask, typedTag = ''): EditSession {
  if (!isNewer(task.updated_at, session.etag)) return session;
  return hasUnsaved(session, typedTag) ? { ...session, conflict: true, error: CONFLICT_MESSAGE } : startSession(task);
}

/**
 * Whether the form holds the dialog still: while it has something unsaved, or shows the conflict banner, a live read changes
 * nothing the dialog shows (the body beside the form keeps the task as it was) until Reload or a save re-bases the form.
 */
export function holdsDialog(session: EditSession, typedTag = ''): boolean {
  return session.conflict || hasUnsaved(session, typedTag);
}

/**
 * The view the dialog draws: the live one, or while the form holds it, the view as it was when the hold began (`held`), with
 * only the note bodies the person expanded since taken from the live one. Returns the held view to keep (undefined when free).
 */
export function dialogView<V extends { bodies: Record<string, unknown> }>(holding: boolean, held: V | undefined, live: V): { shown: V; held: V | undefined } {
  if (!holding) return { shown: live, held: undefined };
  const kept = held ?? live;
  return { shown: { ...kept, bodies: live.bodies }, held: kept };
}

/** Why the dialog cannot edit the task, empty when it can: a closed task, or one of a closed initiative. */
export function readOnlyReason(task: Pick<EditedTask, 'status'>, initiativeClosed: boolean): string {
  if (task.status === 'closed') return 'This task is closed, so it cannot be edited. Reopen it to edit.';
  if (initiativeClosed) return "This task's initiative is closed, so the task cannot be edited.";
  return '';
}

/** The one read the dialog makes of an initiative: whether it is closed. */
export interface InitiativeReader {
  get(slug: string): Promise<{ status: string }>;
}

/**
 * Whether the initiative `slug` is closed. A read that fails says no: the dialog stays editable and the server's refusal of
 * a write to a closed initiative is what the person then sees.
 */
export async function initiativeClosed(api: InitiativeReader, slug: string): Promise<boolean> {
  try {
    return (await api.get(slug)).status === 'closed';
  } catch {
    return false;
  }
}

/** Whether the form holds something unsaved: a changed field or tag, or a tag typed in the tag field and not yet added (a save adds it). */
export function hasUnsaved(session: EditSession, typedTag = ''): boolean {
  return isDirty(session) || typedTag.trim() !== '';
}

/** Which buttons can be pressed: Apply and Save and close need unsaved changes, no save in flight and a task that can be edited; Cancel always can. */
export function buttonStates(session: EditSession, saving: boolean, readOnly: string, typedTag = ''): { apply: boolean; saveAndClose: boolean; cancel: boolean } {
  const can = !saving && readOnly === '' && hasUnsaved(session, typedTag);
  return { apply: can, saveAndClose: can, cancel: true };
}

/**
 * Whether the fields are locked: on a task that cannot be edited, and while a save is in flight, so that nothing is typed into a
 * form the save's answers then replace (what was typed before the save stays, as the save sent it or as its failure kept it).
 */
export function fieldsLocked(saving: boolean, readOnly: string): boolean {
  return saving || readOnly !== '';
}

/** What closing the dialog does: at once on a clean form (or a read-only one), else ask "Discard changes?". */
export function closeAction(session: EditSession, readOnly: string, typedTag = ''): 'close' | 'confirm' {
  return readOnly === '' && hasUnsaved(session, typedTag) ? 'confirm' : 'close';
}
