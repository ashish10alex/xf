---
status: accepted
---

# The Kindle theme sets type and layout, not only colours

A theme of xf web is 28 colours (`internal/webtheme`), and the page's type and layout are the same in all of them.
Kindle is a theme like the others in the picker and the config, but a page that reads like a Kindle's is mostly its type: in colours alone it looked like a beige xf Light.

- **Its colours are in `internal/webtheme`** with the rest, so it is listed, checked and saved as they are.
- **The rest is `kindle.css`**, where every rule starts from `<html data-theme="kindle">`, so no other theme can be changed by it.
  A test holds it to that.
  Kindle Dark (`kindle-dark`) is the same page in other colours: the rules match any id that starts with `kindle`, and it overrides only the shadow.
- **`kindle.js` loads only when the theme shows**: it draws the place in the file along the foot, and has the editors measure themselves again when the type changes.
  The page's first load has no room for what one theme needs.
- **A code line's height is read from `--lh`** (`lineHeight` in `theme.js`), which was a constant in the compiled SQL pane.
- **Code is ink alone, but errors, warnings and git changes keep a faded colour.**
  Weight and slant can tell a keyword from a comment; they can't be trusted to say something is wrong.
- **The fonts are Literata and Courier Prime**, both under the Open Font License, which is beside them in `assets/fonts`.
  Bookerly, a Kindle's own, is Amazon's and can't be shipped.
  They add about 400 KB to the binary, and a browser fetches them only while the theme shows.

There is no general way for a theme to set type: with one theme doing it, its own stylesheet is less to keep than a format for it.
