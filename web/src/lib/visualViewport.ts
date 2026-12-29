// The on-screen keyboard shrinks and moves the visual viewport, not the layout viewport that a fixed overlay covers. The
// Answer dialog's frame follows the visual one (SPEC 11).

export type Viewport = EventTarget & { offsetTop: number; offsetLeft: number; width: number; height: number };

/** The inline style that lays a fixed element over the visual viewport. */
export type Box = { top: string; left: string; width: string; height: string };

/** Undefined in a browser without a visual viewport: the element then keeps the place its classes give it. */
export function viewportBox(viewport: Viewport | null | undefined): Box | undefined {
  if (viewport === null || viewport === undefined) return undefined;
  const { offsetTop, offsetLeft, width, height } = viewport;
  return { top: `${offsetTop}px`, left: `${offsetLeft}px`, width: `${width}px`, height: `${height}px` };
}

/** Applies the box now and on every `resize` and `scroll` of the viewport, until the returned function is called. */
export function followViewport(viewport: Viewport | null | undefined, apply: (box: Box, resized: boolean) => void): () => void {
  if (viewport === null || viewport === undefined) return () => {};
  const update = (event?: Event) => apply(viewportBox(viewport)!, event?.type === 'resize');
  const events = ['resize', 'scroll'];
  update();
  for (const type of events) viewport.addEventListener(type, update);
  return () => {
    for (const type of events) viewport.removeEventListener(type, update);
  };
}
