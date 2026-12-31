import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import vm from 'node:vm';

// Run the actual served asset with separate browser state for each fixture.
const portalScript = new vm.Script(
  readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8'),
);

function portalContext (globals) {
  const context = vm.createContext(globals);
  portalScript.runInContext(context);
  return context;
}

const context = portalContext({ document: { querySelector: () => null, querySelectorAll: () => [] } });
test('a banner targets only its announcement and moves keyboard focus to it', () => {
  const focused = [];
  const posts = ['first', 'second'].map(id => ({
    dataset: { anchor: 'post-' + id },
    focus () { focused.push(this.id); },
  }));
  portalContext({ document: {
    location: { hash: '#post-second' },
    querySelector: () => null,
    querySelectorAll: selector => selector === '#announcements [data-anchor]' ? posts : [],
  } });
  assert.deepEqual(posts.map(post => post.id), ['post-first', 'post-second']);
  assert.deepEqual(focused, ['post-second']);
});
for (const [name, value, limit, lang, want] of [
  ['title ASCII at boundary', 'a'.repeat(120), 120, 'en', ''],
  ['title supplementary characters at boundary', '🚀'.repeat(120), 120, 'en', ''],
  ['title one over boundary', '🚀'.repeat(121), 120, 'en', 'Use up to 120 characters.'],
  ['brief supplementary characters at boundary', '🚀'.repeat(1200), 1200, 'en', ''],
  ['brief one over boundary', '🚀'.repeat(1201), 1200, 'en', 'Use up to 1200 characters.'],
  ['Danish error', 'ø'.repeat(121), 120, 'da', 'Brug højst 120 tegn.'],
]) {
  test(name, () => {
    assert.equal(typeof context.requestCharacterError, 'function', 'The served asset must supply the real Unicode limit check');
    assert.equal(context.requestCharacterError(value, limit, lang), want);
  });
}

test('changing projects suggests their work type and preserves subsequent edits', () => {
  const listeners = {};
  const field = name => ({
    value: '',
    addEventListener: (type, listener) => { listeners[name + '.' + type] = listener; },
    removeAttribute: () => {},
  });
  const product = field('product');
  const project = field('project');
  const hosting = field('hosting');
  const pace = { closest: () => ({}) };
  const form = {
    elements: { product, project_order: project, request_hosting: hosting, request_pace: pace },
    querySelector: () => ({}),
  };
  const options = { closest: () => form, querySelector: () => ({ querySelectorAll: () => [] }) };
  portalContext({
    document: {
      querySelector: selector => selector === '[data-request-options]' ? options : null,
      querySelectorAll: () => [],
      getElementById: () => null,
    },
    window: { addEventListener: (type, listener) => { listeners[type] = listener; } },
  });
  for (const type of ['app', 'website']) {
    project.value = 'fictional-' + type;
    project.selectedOptions = [{ dataset: { projectProduct: type } }];
    listeners['project.change']();
    assert.equal(product.value, type);
    assert.equal(options.hidden, true);
    product.value = 'service';
    listeners['product.change']();
    listeners.pageshow();
    assert.equal(product.value, 'service');
  }
  project.value = '';
  project.selectedOptions = [{ dataset: {} }];
  listeners['project.change']();
  assert.equal(options.hidden, false);
  assert.equal(product.value, 'service');
});

test('a button stays disabled until every required consent is checked', () => {
  const listeners = {};
  const consents = [{ checked: false }, { checked: false }];
  const button = { disabled: false };
  const hint = { hidden: true };
  const parts = { 'button[type="submit"]': button, '[data-consent-hint]': hint };
  const form = {
    querySelector: (selector) => parts[selector] ?? null,
    querySelectorAll: (selector) => selector === 'input[type="checkbox"][required]' ? consents : [],
    addEventListener: (type, listener) => { listeners[type] = listener; },
  };
  portalContext({
    document: { querySelector: () => null, querySelectorAll: (selector) => selector === '[data-consent]' ? [form] : [] },
    window: { addEventListener: (type, listener) => { listeners[type] = listener; } },
  });
  assert.equal(button.disabled, true, 'the button starts disabled');
  assert.equal(hint.hidden, false, 'the page says why the button is disabled');
  consents[0].checked = true;
  listeners.change();
  assert.equal(button.disabled, true, 'one consent is not enough');
  consents[1].checked = true;
  listeners.change();
  assert.equal(button.disabled, false, 'both consents enable the button');
  assert.equal(hint.hidden, true, 'the reason goes away');
  consents[0].checked = false;
  listeners.pageshow();
  assert.equal(button.disabled, true, 'a restored page is checked again');
});

// Going back to the answer of a form makes the browser ask to send the form again.
for (const [path, want] of [
  ['/portal/requests/ABC/proposal-review', '/portal/requests/ABC?lang=da'],
  ['/portal/requests/ABC', undefined],
  ['/portal/requests/ABC/proposal-acceptance', undefined],
]) {
  test(`the back button ${want ? 'opens the request instead of' : 'is left alone on'} ${path}`, () => {
    let address;
    portalContext({
      document: { documentElement: { lang: 'da' }, location: { pathname: path }, querySelector: () => null, querySelectorAll: () => [] },
      window: { history: { replaceState: (state, title, url) => { address = url; } } },
    });
    assert.equal(address, want);
  });
}

// The page with one email field. The script puts its suggestion after the field.
function emailDocument (lang, field) {
  field.after = (hint) => { field.hint = hint; };
  return {
    documentElement: { lang },
    querySelector: () => null,
    querySelectorAll: (selector) => selector === 'input[type="email"]' ? [field] : [],
    createElement: () => ({ textContent: '', attributes: {}, setAttribute (name, value) { this.attributes[name] = value; } }),
  };
}

// cspell:words adresse blåbærgård bogstaver brug kontakt sende søren
for (const [lang, want] of [['en', /^We can’t send email .* Use another address/], ['da', /^Vi kan ikke sende .* Brug en anden adresse/]]) {
  test(`an address with letters before the @ is explained while it is typed (${lang})`, () => {
    let typed;
    const field = { value: '', message: null, setCustomValidity (text) { this.message = text; }, addEventListener: (type, listener) => { if (type === 'input') typed = listener; } };
    const document = emailDocument(lang, field);
    portalContext({ document });
    assert.equal(field.message, '');
    for (const value of ['ned@example.com', 'kontakt@blåbærgård.example', 'ø', 'ned']) {
      field.value = value;
      typed();
      assert.equal(field.message, '', value);
    }
    for (const value of ['søren@example.com', 'søren@blåbærgård.example']) {
      field.value = value;
      typed();
      assert.match(field.message, want, value);
    }
  });
}

// cspell:words gmai gmial hotmai hotmial icloud iclould mente
for (const [lang, question] of [['en', 'Did you mean'], ['da', 'Mente du']]) {
  test(`a common misspelling gets a suggestion that does not block saving (${lang})`, () => {
    let typed;
    const field = { value: 'anna@gmial.com', message: null, setCustomValidity (text) { this.message = text; }, addEventListener: (type, listener) => { if (type === 'input') typed = listener; } };
    portalContext({ document: emailDocument(lang, field) });
    assert.equal(field.hint.textContent, `${question} anna@gmail.com?`, 'a saved address is checked too');
    assert.equal(field.hint.attributes.role, 'status', 'screen readers hear the suggestion');
    for (const [value, meant] of [['Anna.B@Hotmial.com', 'Anna.B@hotmail.com'], [' anna@iclould.com ', 'anna@icloud.com']]) {
      field.value = value;
      typed();
      assert.equal(field.hint.textContent, `${question} ${meant}?`, value);
      assert.equal(field.message, '', 'the customer can keep the address');
    }
    for (const value of ['', 'anna', 'anna@', 'anna@gmai', 'anna@gmail.com', 'anna@hotmail.dk', 'anna@outlook.dk', 'anna@live.dk', 'anna@example.com', 'anna@constructor']) {
      field.value = value;
      typed();
      assert.equal(field.hint.textContent, '', value);
    }
  });
}

test('a photo is drawn again, small enough for the website and the right way up', async () => {
  const drawn = [];
  const canvas = {
    getContext: () => ({
      fillRect: () => {},
      drawImage: (_, x, y, width, height) => drawn.push([x, y, width, height]),
    }),
    toBlob: (done, type) => done(new Blob(['a smaller picture'], { type })),
  };
  class DataTransfer {
    files = [];
    items = { add: file => this.files.push(file) };
  }
  const photo = new File(['a large photo'], 'IMG_0001.jpg', { type: 'image/jpeg' });
  for (const [width, height, want] of [
    [4032, 3024, [1280, 960]],
    [3024, 4032, [960, 1280]],
    [640, 480, [640, 480]],
    [9000, 1, [1280, 1]],
  ]) {
    const page = portalContext({
      createImageBitmap: async () => ({ width, height, close: () => {} }),
      DataTransfer,
      document: { createElement: () => canvas, querySelector: () => null, querySelectorAll: () => [] },
      File,
    });
    const [sent] = await page.smallerPicture(photo, 1280);
    assert.deepEqual([canvas.width, canvas.height], want);
    assert.deepEqual(drawn.at(-1), [0, 0, ...want]);
    assert.equal(sent.name, 'IMG_0001.jpg');
    assert.equal(sent.type, 'image/jpeg');
    assert.equal(await sent.text(), 'a smaller picture');
  }
});

test('a chosen file is sent only when it became a picture', async () => {
  for (const [broken, message] of [[false, ''], [true, 'Choose a JPEG or PNG picture.']]) {
    let change;
    const field = {
      addEventListener: (_, listener) => { change = listener; },
      dataset: { pictureSide: '1280' },
      files: [new File(['chosen'], 'chosen.png')],
      setCustomValidity: said => { field.said = said; },
    };
    portalContext({
      createImageBitmap: async () => { if (broken) throw new Error('not a picture'); return { width: 10, height: 10, close: () => {} }; },
      DataTransfer: class { files = []; items = { add: file => this.files.push(file) }; },
      document: {
        createElement: () => ({ getContext: () => ({ fillRect: () => {}, drawImage: () => {} }), toBlob: done => done(new Blob(['drawn'])) }),
        documentElement: { lang: 'en' },
        querySelector: () => null,
        querySelectorAll: wanted => wanted.includes('data-picture-side') ? [field] : [],
      },
      File,
    });
    const ready = change();
    assert.equal(field.said, 'Wait a moment while the picture is made smaller.');
    await ready;
    assert.equal(field.said, message);
    assert.equal(await field.files[0].text(), broken ? 'chosen' : 'drawn');
  }
});

test('the error summary receives focus after a form submission', () => {
  let focused = false;
  const summary = { focus() { focused = this.tabIndex === -1; } };
  const document = {
    querySelector: selector => selector.includes('[role="alert"]') ? summary : null,
    querySelectorAll: () => [],
  };
  vm.runInNewContext(readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8'), { document });
  assert.equal(focused, true);
});

test('a private person is not stopped by the company fields they cannot see', () => {
  const events = {};
  const kind = { value: 'company', addEventListener(type, fn) { events[type] = fn; } };
  const company = [{ disabled: false }, { disabled: false }];
  const introduction = { querySelector: () => kind, querySelectorAll: selector => selector === '.introduction-company input' ? company : [] };
  const document = { querySelector: () => null, querySelectorAll: selector => selector === '.request-introduction' ? [introduction] : [] };
  const window = { addEventListener(type, fn) { events[type] = fn; } };
  vm.runInNewContext(readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8'), { document, window });
  const disabled = () => company.map(field => field.disabled);
  assert.deepEqual(disabled(), [false, false]);
  kind.value = 'private';
  events.change();
  assert.deepEqual(disabled(), [true, true]);
  kind.value = 'company';
  events.pageshow();
  assert.deepEqual(disabled(), [false, false]);
});

test('delivery feedback and project reviews require details only for corrections and questions', () => {
  const events = {};
  const outcome = { value: 'works', addEventListener(type, fn) { events[type] = fn; } };
  const details = {
    value: '',
    dataset: { characterLimit: '1000' },
    maxLength: 2000,
    addEventListener(type, fn) { events[type] = fn; },
    setCustomValidity(text) { this.error = text; },
    setAttribute(name, value) { this[name] = value; },
    removeAttribute(name) { delete this[name]; },
  };
  const form = {
    elements: { outcome, details },
    querySelector: () => ({ textContent: 'Explain what should change.' }),
  };
  const document = {
    querySelector: () => null,
    querySelectorAll: selector => selector === '.project-feedback-form' ? [form] : [],
    documentElement: { lang: 'en' },
  };
  const window = { addEventListener(type, fn) { events[type] = fn; } };
  vm.runInNewContext(readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8'), { document, window });
  assert.equal(details.required, false);
  for (const choice of ['problem', 'question', 'change']) {
    outcome.value = choice;
    details.value = '   ';
    events.change();
    assert.equal(details.required, true);
    assert.equal(details.error, 'Explain what should change.');
    events.invalid();
    assert.equal(details['aria-invalid'], 'true');
    details.value = 'a'.repeat(1001);
    events.input();
    assert.equal(details.error, 'Use up to 1000 characters.');
    assert.equal(details['aria-invalid'], 'true');
    details.value = 'A correction';
    events.input();
    assert.equal(details.error, '');
    assert.equal(details['aria-invalid'], undefined);
  }
  outcome.value = 'looks-right';
  details.value = '';
  events.pageshow();
  assert.equal(details.required, false);
  assert.equal(details.error, '');
});

test('leaving a page asks first when a longer text on it is not saved', () => {
  const page = ({ text = '', saved = text, refused = false } = {}) => {
    const field = { value: text, defaultValue: saved };
    const listeners = {};
    const shown = {};
    const form = {
      elements: [{ value: 'a choice has no first value' }, field],
      matches: () => refused,
      querySelectorAll: () => [field],
      addEventListener: (type, listener) => { listeners[type] = listener; },
    };
    portalContext({
      document: { querySelector: () => null, querySelectorAll: selector => selector === 'form[method="post"]' ? [form] : [] },
      window: { addEventListener: (type, listener) => { shown[type] = listener; } },
    });
    return {
      type (value) { field.value = value; listeners.input(); },
      submit: (stopped = false) => listeners.submit({ defaultPrevented: stopped }),
      asks () {
        let asked = false;
        shown.beforeunload?.({ preventDefault: () => { asked = true; } });
        return asked;
      },
    };
  };

  const fresh = page({ text: 'Saved' });
  assert.equal(fresh.asks(), false, 'saved text is safe');
  fresh.type('Saved and more');
  assert.equal(fresh.asks(), true, 'typed text would be lost');
  fresh.submit(true);
  assert.equal(fresh.asks(), true, 'a stopped form was not sent');
  fresh.submit();
  assert.equal(fresh.asks(), false, 'sending the form saves the text');
  assert.equal(fresh.asks(), true, 'a question from another form kept the page open, so the text was not sent');
  fresh.type('Saved again');
  assert.equal(fresh.asks(), true, 'text typed after sending would be lost');
  fresh.type('Saved');
  assert.equal(fresh.asks(), false, 'the saved text is back');

  const refused = page({ text: 'Refused', refused: true });
  assert.equal(refused.asks(), true, 'a refused text is not saved');
  refused.submit();
  assert.equal(refused.asks(), false, 'the correction is on its way');
  assert.equal(page({ refused: true }).asks(), false, 'an empty form has nothing to lose');
});
