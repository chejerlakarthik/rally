import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import resolveConfig from 'tailwindcss/resolveConfig';
// @ts-expect-error The Tailwind config is plain JavaScript with no type declarations.
import tailwindConfig, { darkVariables } from '../../../tailwind.config.js';
import RSVPButton from './RSVPButton';
import type { RSVPStatus } from '../../types';

// WCAG 2.x AA for normal-size text. The labels are text-xs on phones.
const AA_NORMAL_TEXT = 4.5;
// The buttons sit on a card, so a button with no fill shows the card surface.
const CARD_FILL = 'bg-white';

type Theme = 'light' | 'dark';
type Rgb = [number, number, number];
type ColorScale = Record<string, string | Record<string, string>>;

const theme = resolveConfig(tailwindConfig).theme as unknown as {
  backgroundColor: ColorScale;
  textColor: ColorScale;
};

/** Resolve a utility such as `bg-amber-700` to the colour it paints in a theme. */
function colorOf(utility: string, mode: Theme): Rgb {
  const [, kind, name] = utility.match(/^(bg|text)-(.+)$/)!;
  const scale = kind === 'bg' ? theme.backgroundColor : theme.textColor;
  const [palette, shade] = name.split('-');
  const nested = scale[palette];
  const value = (scale[name] ?? (typeof nested === 'object' ? nested[shade] : nested)) as string;

  // Themed tokens look like `rgb(var(--surface-card, 255 255 255) / <alpha-value>)`.
  const themed = value.match(/var\((--[\w-]+), (\d+) (\d+) (\d+)\)/);
  if (themed) {
    const dark = (darkVariables as Record<string, string>)[themed[1]];
    const channels = mode === 'dark' ? dark.split(' ') : themed.slice(2);
    return channels.map(Number) as Rgb;
  }
  const hex = value.replace('#', '');
  const full = hex.length === 3 ? [...hex].map((c) => c + c).join('') : hex;
  return full.match(/../g)!.map((channel) => parseInt(channel, 16)) as Rgb;
}

function luminance(rgb: Rgb) {
  const [r, g, b] = rgb.map((channel) => {
    const c = channel / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: Rgb, b: Rgb) {
  const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (light + 0.05) / (dark + 0.05);
}

/** Every text/fill pair a rendered button can show: at rest and on hover. */
function pairsOf(button: HTMLElement) {
  const classes = button.className.split(/\s+/);
  const text = classes.find((c) => /^text-(white|[a-z]+-\d+)$/.test(c))!;
  const rest = classes.find((c) => /^bg-/.test(c)) ?? CARD_FILL;
  const hover = classes.find((c) => /^hover:bg-/.test(c))?.replace('hover:', '');
  return [rest, ...(hover && !button.hasAttribute('disabled') ? [hover] : [])].map((fill) => ({ text, fill }));
}

const statuses: (RSVPStatus | undefined)[] = [undefined, 'in', 'maybe', 'out', 'waitlisted'];
const cases = statuses.flatMap((currentStatus) => [
  { name: `${currentStatus ?? 'no answer'}`, props: { currentStatus } },
  { name: `${currentStatus ?? 'no answer'}, RSVP closed`, props: { currentStatus, disabled: true } },
  { name: `${currentStatus ?? 'no answer'}, full and started`, props: { currentStatus, inDisabled: true, isFull: true } },
]);

describe('RSVPButton label contrast', () => {
  it('computes the WCAG ratio from the Tailwind palette', () => {
    // Sanity anchors: white on amber-500 was the reported failure.
    expect(contrast([255, 255, 255], [0, 0, 0])).toBeCloseTo(21, 5);
    expect(contrast(colorOf('text-white', 'light'), [245, 158, 11])).toBeCloseTo(2.15, 2);
  });

  it.each(cases)('keeps every label at 4.5:1 or better in both themes ($name)', ({ props }) => {
    render(<RSVPButton onRSVP={vi.fn()} {...props} />);

    for (const button of screen.getAllByRole('button')) {
      // Opacity would blend the label into the card and void the ratios below.
      expect(button.className).not.toMatch(/opacity-/);

      for (const { text, fill } of pairsOf(button)) {
        for (const mode of ['light', 'dark'] as const) {
          const ratio = contrast(colorOf(text, mode), colorOf(fill, mode));
          expect(ratio, `${button.textContent}: ${text} on ${fill} (${mode})`).toBeGreaterThanOrEqual(AA_NORMAL_TEXT);
        }
      }
    }
  });
});
