// CSS colours as the numbers a shader takes. The skins are CSS tokens, so
// the page's own colour parser reads them; passing it in keeps this module
// free of the page, and Node tests give one of their own.

// toRgba returns [r, g, b, a], each 0..1 and not premultiplied. A token that
// is no colour throws: drawn as black or as nothing it would look like a
// skin, and the mistake would go unseen.
export function toRgba(cssColour, parse = globalThis.d3.color) {
  const parsed = parse(cssColour);
  if (!parsed) throw new Error(`not a colour: ${JSON.stringify(cssColour)}`);
  const { r, g, b, opacity } = parsed.rgb();
  return [r / 255, g / 255, b / 255, opacity];
}
