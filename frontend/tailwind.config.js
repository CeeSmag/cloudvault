/** @type {import('tailwindcss').Config} */

// Colour scales built from src/assets/palette.css. Components keep using the
// same Tailwind names (vault, slate, primary, ...) so the whole UI follows the
// palette from one place. Shades marked "derived" are blends between two
// palette colours where the palette has no value of its own.
// Contrast rules (WCAG 2.1 AA), checked in docs/design-tokens.md:
//   - text slate-100..500 on vault-950..800 >= 4.5:1
//   - white text on primary/rose/emerald/sky/purple-500 and -600 >= 4.5:1
//   - the brand Indian Red (#D97757) is primary-400: accent text, icons and
//     focus rings (5.3:1 on vault-900); it is too light for white button text.

const vault = {
  // warm charcoal surfaces (dark theme)
  50: '#f4f3ee', // --brand-white-smoke
  100: '#e8e6dc', // --linen-400
  200: '#d7d7d5', // --home-light-gray
  300: '#b1ada1', // --brand-dark-gray
  400: '#898781', // --gray-600
  500: '#5f5e5a', // --dimgray-400
  600: '#454442', // --darkslategray-100
  700: '#383835', // --darkslategray-400
  800: '#30302e', // --darkslategray-700
  850: '#282826', // derived
  900: '#1f1e1c', // derived
  950: '#141413' // --black-1000
}

const slate = {
  // warm neutral text
  50: '#faf9f5', // --whitesmoke-700
  100: '#f4f3ee', // --brand-white-smoke
  200: '#e8e6dc', // --linen-400
  300: '#d2d1c7', // --lightgray-400
  400: '#b1ada1', // --brand-dark-gray
  500: '#a29f95', // --darkgray-400
  600: '#7b7974', // --gray-500
  700: '#52514e', // --dimgray-600
  800: '#383835', // --darkslategray-400
  900: '#262624', // derived
  950: '#141413' // --black-1000
}

const primary = {
  // terracotta, built around the brand Indian Red
  50: '#fcf4f0', // --seashell-100
  100: '#f9ece7', // --linen-100
  200: '#f3c5b2', // --peachpuff-100
  300: '#f09978', // --darksalmon-100
  400: '#d97757', // --brand-indian-red
  500: '#c25124', // --chocolate-200
  600: '#ae461c', // --sienna-300
  700: '#993d19', // --sienna-100
  800: '#863311', // --saddlebrown-100
  900: '#712b0f', // --saddlebrown-200
  950: '#4b1b08' // --saddlebrown-400
}

const rose = {
  // danger / errors
  50: '#fff0f0', // --lavenderblush-100
  100: '#ffe5e5', // --mistyrose-100
  200: '#f4abab', // --lightpink-100
  300: '#f09595', // --lightcoral-300
  400: '#ec7e7e', // --lightcoral-100
  500: '#d03b3b', // --firebrick-100
  600: '#b93535', // --brown-200
  700: '#a32c2c', // --brown-100
  800: '#8e2626', // --brown-300
  900: '#641919', // --maroon-100
  950: '#511212' // --maroon-200
}

const emerald = {
  // success
  50: '#effbef', // --honeydew-100
  100: '#dcf6dc', // --honeydew-200
  200: '#a9eeaf', // derived
  300: '#7ee787', // --lightgreen-100
  400: '#61c454', // --lightgreen-200
  500: '#3fb950', // --forestgreen-100
  600: '#107c41', // --seagreen-200
  700: '#1a5c3a', // --seagreen-300
  800: '#154a2f', // derived
  900: '#0f3622', // derived
  950: '#0a2417' // derived
}

const amber = {
  // warnings
  50: '#fdf8ec', // derived
  100: '#faefd2', // derived
  200: '#f5db9a', // --navajowhite-100
  300: '#e6c07b', // --burlywood-100
  400: '#f5be4f', // --goldenrod-200
  500: '#febc2e', // --goldenrod-100
  600: '#d19a66', // --burlywood-200
  700: '#a5743d', // derived
  800: '#7a5427', // derived
  900: '#4f3719', // derived
  950: '#2e200f' // derived
}

const sky = {
  // information / video streams
  50: '#e6edf3', // --aliceblue-100
  100: '#d3e4f8', // derived
  200: '#b9d5f6', // derived
  300: '#9fc5f4', // --lightskyblue-100
  400: '#61aeee', // --deepskyblue-100
  500: '#2680d9', // --cornflowerblue-300
  600: '#256bc1', // --cornflowerblue-400
  700: '#184e95', // --darkslateblue-100
  800: '#123b70', // derived
  900: '#0c284c', // derived
  950: '#07182e' // derived
}

const purple = {
  // video optimisation
  50: '#f6effa', // derived
  100: '#ecdff5', // derived
  200: '#cbcadb', // --lightsteelblue-200
  300: '#d6a2e6', // derived
  400: '#c678dd', // --orchid-100
  500: '#9a64d9', // derived
  600: '#8250df', // --mediumslateblue-100
  700: '#6a40b8', // derived
  800: '#523190', // derived
  900: '#3a2266', // derived
  950: '#24153f' // derived
}

export default {
  content: ['./index.html', './src/**/*.{vue,js,ts,jsx,tsx}'],
  darkMode: 'class',
  theme: {
    extend: {
      colors: {
        vault,
        slate,
        primary,
        indigo: primary,
        rose,
        red: rose,
        emerald,
        green: emerald,
        amber,
        yellow: amber,
        sky,
        blue: sky,
        purple,
        violet: purple
      }
    }
  },
  plugins: []
}
