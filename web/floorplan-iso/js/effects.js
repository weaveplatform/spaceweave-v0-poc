// The two whole-picture effects a skin can switch on through --solids-filter:
// the sketch skin's wobbling ink and the neon skin's glow. They are kept
// apart from either renderer because both need the same two filters in the
// page: the SVG renderer applies them to its group of blocks, and with the
// WebGL renderer the stylesheet applies them to the canvas, which resolves
// url(#sketch) and url(#glow) against the document like any other element.
// The sizes are user units: the SVG's own before its zoom, CSS pixels on the
// canvas.
export const EFFECT_FILTERS = `
    <filter id="sketch" x="-5%" y="-5%" width="110%" height="110%">
      <feTurbulence type="fractalNoise" baseFrequency="0.035" numOctaves="2" seed="7" result="noise"/>
      <feDisplacementMap in="SourceGraphic" in2="noise" scale="2.6" xChannelSelector="R" yChannelSelector="G"/>
    </filter>
    <filter id="glow" x="-10%" y="-10%" width="120%" height="120%">
      <feGaussianBlur in="SourceGraphic" stdDeviation="2.2" result="blur"/>
      <feMerge><feMergeNode in="blur"/><feMergeNode in="SourceGraphic"/></feMerge>
    </filter>`;
