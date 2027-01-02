import { describe, expect, it } from 'vitest';
import { computePopoverPosition } from './popover';

describe('computePopoverPosition', () => {
  it('opens below and left-aligned when ample space exists', () => {
    const pos = computePopoverPosition(
      { left: 120, right: 140, top: 80, bottom: 100 },
      { preferredWidth: 336, preferredMaxHeight: 380, viewportWidth: 1440, viewportHeight: 900 }
    );
    expect(pos.placement).toBe('bottom');
    expect(pos.left).toBe(120);
    expect(pos.top).toBe(106);
    expect(pos.width).toBe(336);
    expect(pos.maxHeight).toBe(380);
  });

  it('shifts left when opening on the rightmost column so it never clips past the right edge', () => {
    const pos = computePopoverPosition(
      { left: 1380, right: 1410, top: 80, bottom: 100 },
      { preferredWidth: 336, preferredMaxHeight: 380, viewportWidth: 1440, viewportHeight: 900 }
    );
    expect(pos.left + pos.width).toBeLessThanOrEqual(1440 - 8);
    expect(pos.left).toBe(1410 - 336);
    expect(pos.placement).toBe('bottom');
  });

  it('clamps to viewport margin when trigger is flush against the right edge', () => {
    const pos = computePopoverPosition(
      { left: 1425, right: 1440, top: 80, bottom: 100 },
      { preferredWidth: 336, preferredMaxHeight: 380, viewportWidth: 1440, viewportHeight: 900 }
    );
    expect(pos.left).toBe(1440 - 336 - 8);
    expect(pos.left + pos.width).toBe(1440 - 8);
  });

  it('flips above the trigger when insufficient space exists below', () => {
    const pos = computePopoverPosition(
      { left: 200, right: 220, top: 780, bottom: 800 },
      { preferredWidth: 336, preferredMaxHeight: 380, viewportWidth: 1440, viewportHeight: 900 }
    );
    expect(pos.placement).toBe('top');
    expect(pos.top + pos.maxHeight).toBeLessThanOrEqual(780);
    expect(pos.top).toBeGreaterThanOrEqual(8);
  });

  it('shrinks width gracefully on narrow viewports without overflowing left or right', () => {
    const pos = computePopoverPosition(
      { left: 260, right: 290, top: 80, bottom: 100 },
      { preferredWidth: 336, preferredMaxHeight: 380, viewportWidth: 320, viewportHeight: 640 }
    );
    expect(pos.width).toBe(304);
    expect(pos.left).toBe(8);
    expect(pos.left + pos.width).toBe(312);
  });
});
