// Links of a description in the Answer dialog open in a new tab: following one in the same tab would throw away the
// dialog and what was picked and written in it.

/** The one call a clicked element is asked: its nearest ancestor (or itself) that matches. */
interface Clicked {
  closest(selector: string): { target: string } | null;
}

/** Marks the description link that was clicked, if any, to open in a new tab; the renderer already sets `rel`. */
export function openInNewTab(clicked: Clicked | null): void {
  const link = clicked?.closest('.description a');
  if (link !== null && link !== undefined) link.target = '_blank';
}

/** An action for the element that holds the descriptions: their links are marked as they are clicked. */
export function linksInNewTab(node: HTMLElement): { destroy: () => void } {
  const onclick = (event: Event) => openInNewTab(event.target as Element | null);
  node.addEventListener('click', onclick);
  return { destroy: () => node.removeEventListener('click', onclick) };
}
