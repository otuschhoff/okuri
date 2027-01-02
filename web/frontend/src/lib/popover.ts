export interface RectLike {
  left: number;
  right: number;
  top: number;
  bottom: number;
}

export interface PopoverLayoutOptions {
  preferredWidth: number;
  preferredMaxHeight: number;
  viewportWidth: number;
  viewportHeight: number;
  margin?: number;
  gap?: number;
  minBelowSpace?: number;
}

export interface PopoverLayout {
  left: number;
  top: number;
  width: number;
  maxHeight: number;
  placement: 'bottom' | 'top';
}

/**
 * Computes fixed-position coordinates for a dropdown/auto-filter popover anchored to
 * `anchor`, clamping horizontally and vertically so the menu is never clipped by the
 * viewport edges or by parent `overflow: auto` table scroll containers.
 */
export function computePopoverPosition(
  anchor: RectLike,
  opts: PopoverLayoutOptions
): PopoverLayout {
  const margin = opts.margin ?? 8;
  const gap = opts.gap ?? 6;
  const minBelowSpace = opts.minBelowSpace ?? 220;

  const vw = Math.max(opts.viewportWidth, margin * 2 + 120);
  const vh = Math.max(opts.viewportHeight, margin * 2 + 120);
  const width = Math.min(opts.preferredWidth, vw - margin * 2);

  // Prefer left-aligned with trigger; when that overflows the right viewport edge,
  // shift to right-align with trigger and clamp inside [margin, vw - width - margin].
  let left = anchor.left;
  if (left + width > vw - margin) {
    left = anchor.right - width;
  }
  left = Math.max(margin, Math.min(left, vw - width - margin));

  const spaceBelow = Math.max(0, vh - anchor.bottom - gap - margin);
  const spaceAbove = Math.max(0, anchor.top - gap - margin);

  if (spaceBelow >= minBelowSpace || spaceBelow >= spaceAbove) {
    const maxHeight = Math.max(120, Math.min(opts.preferredMaxHeight, spaceBelow));
    const top = Math.max(margin, Math.min(anchor.bottom + gap, vh - margin - maxHeight));
    return { left, top, width, maxHeight, placement: 'bottom' };
  }

  const maxHeight = Math.max(120, Math.min(opts.preferredMaxHeight, spaceAbove));
  const top = Math.max(margin, anchor.top - gap - maxHeight);
  return { left, top, width, maxHeight, placement: 'top' };
}
