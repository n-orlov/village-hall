// The initiative edit dialog's form model (PRD R10), with no DOM: when the form differs from the initiative as last saved, which of
// its buttons can be pressed and what closing does. It reuses the task dialog's rules (lib/taskEditSession.ts: the fields lock while a
// save is in flight, a clean form closes at once and a dirty one asks "Discard changes") and its close guard (lib/closeGuard.ts).
// An initiative has no If-Match: a save sends every field and the last save wins, so there is no conflict state here.
import { fieldsLocked } from './taskEditSession';
import { parseTags, type InitiativeEdit } from './initiatives';

/** The form as a save reads it: text trimmed, the tags as one normal line, the targets trimmed. What two forms are compared by. */
export function normalised(form: InitiativeEdit): InitiativeEdit {
  return {
    title: form.title.trim(),
    description: form.description.trim(),
    tags: parseTags(form.tags).join(', '),
    targetStart: form.targetStart.trim(),
    targetEnd: form.targetEnd.trim(),
  };
}

const FIELDS: readonly (keyof InitiativeEdit)[] = ['title', 'description', 'tags', 'targetStart', 'targetEnd'];

/** The fields of `form` that a save would change against `base`: blanks around text and spacing in the tag line are no change. */
export function changedFields(base: InitiativeEdit, form: InitiativeEdit): (keyof InitiativeEdit)[] {
  const was = normalised(base);
  const now = normalised(form);
  return FIELDS.filter((field) => was[field] !== now[field]);
}

/** Whether the form holds something unsaved. */
export function initiativeDirty(base: InitiativeEdit, form: InitiativeEdit): boolean {
  return changedFields(base, form).length > 0;
}

/** Which buttons can be pressed: Apply and Save and close need unsaved changes and no save in flight; Cancel always can. */
export function initiativeButtons(base: InitiativeEdit, form: InitiativeEdit, saving: boolean): { apply: boolean; saveAndClose: boolean; cancel: boolean } {
  const can = !saving && initiativeDirty(base, form);
  return { apply: can, saveAndClose: can, cancel: true };
}

/** Whether the fields are locked: while a save is in flight (the same rule as the task dialog's). */
export function initiativeLocked(saving: boolean): boolean {
  return fieldsLocked(saving, '');
}

/** What Cancel does: close at once on a clean form, else ask "Discard changes?". */
export function initiativeCloseAction(base: InitiativeEdit, form: InitiativeEdit): 'close' | 'confirm' {
  return initiativeDirty(base, form) ? 'confirm' : 'close';
}

/** The form after a save that went through: the saved values are the new baseline, shown as the save read them. */
export function savedForm(form: InitiativeEdit): InitiativeEdit {
  return normalised(form);
}
