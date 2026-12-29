// A long description collapses (SPEC 11, Long descriptions): whether one is long is measured as drawn, and measured
// again when the box of its text changes size, which a new width and a new text both do. Nothing here runs on a timer.

/** The lines of body text a collapsed description shows. */
export const COLLAPSED_LINES = 12;

/** Whether a text drawn this high runs past the collapsed lines. A pixel of rounding is let pass. */
export const isTall = (height: number, lineHeight: number): boolean => height > COLLAPSED_LINES * lineHeight + 1;

/** Reports whether the node's text is tall, when it is first observed and again each time its box changes size. */
export function watchTall(node: HTMLElement, report: (tall: boolean) => void) {
  const observer = new ResizeObserver(() => report(isTall(node.offsetHeight, parseFloat(getComputedStyle(node).lineHeight))));
  observer.observe(node);
  return { destroy: () => observer.disconnect() };
}

/**
 * Whether keyboard focus landed on something the collapsed box cuts off: the description must then expand to show it.
 * A pointer's focus is not `:focus-visible` and leaves the description as it is.
 */
export function focusIsHidden(target: Element, box: Element): boolean {
  return target.matches(':focus-visible') && target.getBoundingClientRect().bottom > box.getBoundingClientRect().bottom + 0.5;
}
