// The portal uses opaque sRGB colors for the fields and their borders.
// Axe checks text contrast. Check the boundary of each form control as well.
export async function inspectPortal(page) {
  return page.evaluate(() => {
    const errors = new Set();
    function luminance(colour) {
      const match = /^rgb\((\d+), (\d+), (\d+)\)$/.exec(colour);
      if (!match) return NaN;
      const [red, green, blue] = match.slice(1).map(channel => {
        const value = Number(channel) / 255;
        return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
    }

    for (const field of document.querySelectorAll('input:not([type="checkbox"], [type="radio"]), select, textarea, .operator-secondary')) {
      if (!field.checkVisibility() || field.matches(":disabled")) continue;
      const style = getComputedStyle(field);
      const line = luminance(style.borderTopColor);
      const fill = luminance(style.backgroundColor);
      const ratio = (Math.max(line, fill) + 0.05) / (Math.min(line, fill) + 0.05);
      if (!parseFloat(style.borderTopWidth) || !(ratio >= 3)) {
        errors.add("low control contrast on " + field.localName + (field.id ? "#" + field.id : ""));
      }
      if (field.getAttribute("aria-invalid") === "true" &&
          parseFloat(style.borderInlineStartWidth) <= parseFloat(style.borderInlineEndWidth)) {
        errors.add("invalid field lacks a non-colour border cue on " + (field.id || field.name));
      }
    }

    for (const field of document.querySelectorAll("textarea, input")) {
      const localized = /^(?:proposal-appointment-terms|processing-schedule|title|text|words)-(en|da)$/.exec(field.id || field.name);
      if (localized && field.lang !== localized[1]) errors.add("wrong language on " + localized[0]);
    }

    // A picture that a customer saved has no size in the page, so its frame must reserve the space.
    for (const name of ["news-picture", "materials-photo", "materials-logo"]) {
      const picture = new Image();
      picture.className = name;
      document.body.append(picture);
      if (!/^\d/.test(getComputedStyle(picture).aspectRatio)) errors.add("no space reserved for ." + name);
      picture.remove();
    }

    for (const day of document.querySelectorAll('.booking-day-navigation [aria-current="date"]')) {
      if (!getComputedStyle(day).textDecorationLine.includes("underline")) errors.add("selected date relies on colour alone");
    }
    // Text that was never saved must not be lost without a question. An ordinary page asks nothing.
    const asks = () => !window.dispatchEvent(new Event("beforeunload", { cancelable: true }));
    const written = [...document.querySelectorAll('form[method="post"] textarea')];
    const refused = written.some(field => field.value.trim() && field.form.matches('[data-unsaved="true"], :has([aria-invalid="true"])'));
    if (asks() !== refused) errors.add(refused ? "refused text can be lost" : "leaving asks although nothing was typed");
    for (const field of refused ? [] : written) {
      const saved = field.value;
      for (const [text, typed] of [[saved + " More", true], [saved, false]]) {
        field.value = text;
        field.dispatchEvent(new Event("input", { bubbles: true }));
        if (asks() !== typed) errors.add("wrong question about unsaved text on " + (field.id || field.name));
      }
    }
    const summary = document.querySelector('#request-corrections, main [role="alert"]');
    if (summary && summary.checkVisibility() && document.activeElement !== summary) errors.add("unfocused error summary");
    return [...errors];
  });
}
