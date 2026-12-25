import colors from 'tailwindcss/colors';
import plugin from 'tailwindcss/plugin';

// Keep the light palette. In dark mode, surfaces, text and borders use
// different shades so that white button labels still work on solid fills.
const palettes = {
  slate: colors.slate, primary: colors.cyan, secondary: colors.amber,
  amber: colors.amber, blue: colors.blue, emerald: colors.emerald,
  green: colors.green, orange: colors.orange, red: colors.red,
  sky: colors.sky, violet: colors.violet,
};
// Exported so the contrast test can read the dark-theme values.
export const darkVariables = {};

function themedColor(name, light, dark) {
  const rgb = hex => hex.slice(1).match(/../g).map(channel => parseInt(channel, 16)).join(' ');
  darkVariables['--' + name] = rgb(dark);
  return `rgb(var(--${name}, ${rgb(light)}) / <alpha-value>)`;
}

function themedShades(role, shades) {
  const result = {};
  for (const [name, palette] of Object.entries(palettes)) {
    for (const [light, dark] of Object.entries(shades)) {
      result[`${name}-${light}`] = themedColor(`${role}-${name}-${light}`, palette[light], palette[dark]);
    }
  }
  return result;
}

const surfaces = themedShades('surface', { 50: 950, 100: 800, 200: 700, 300: 600 });
const borders = themedShades('line', { 100: 800, 200: 700, 300: 600, 400: 500 });
const ink = themedShades('ink', { 300: 500, 400: 400, 500: 400, 600: 300, 700: 300, 800: 200, 900: 100, 950: 50 });
// These button fills carry white labels. Darken them for readable contrast.
for (const [name, light, dark] of [
  ['primary', 600, 700], ['primary', 700, 800], ['primary', 800, 900],
  ['green', 600, 700], ['amber', 500, 700],
  ['secondary', 500, 700], ['secondary', 600, 800],
]) {
  const palette = palettes[name];
  surfaces[`${name}-${light}`] = themedColor(`surface-${name}-${light}`, palette[light], palette[dark]);
}
surfaces.white = themedColor('surface-card', '#ffffff', colors.slate[900]);

/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  theme: {
    extend: {
      colors: { primary: colors.cyan, secondary: colors.amber },
      backgroundColor: surfaces,
      textColor: ink,
      borderColor: borders,
      divideColor: borders,
      ringColor: borders,
    },
  },
  plugins: [plugin(({ addBase }) => addBase({ 'html.dark': darkVariables }))],
}
