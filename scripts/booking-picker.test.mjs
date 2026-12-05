import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import vm from 'node:vm';

const script = readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8');

function bookingWeek({ compact, selected }) {
  const action = { hidden: false };
  const selection = { textContent: '', hidden: true };
  const slotLabels = ['Friday 11 December, 16:30', '', 'Sunday 13 December, 09:00'];
  const days = [true, false, true].map((available, index) => {
    const heading = { id: index === selected ? 'booking-selected-day' : '', removeAttribute(name) { delete this[name]; } };
    const slots = available ? [{ checked: false, disabled: false, getAttribute: () => slotLabels[index] }] : [];
    return {
      heading, slots, dataset: { selected: String(index === selected) }, hidden: false,
      querySelector: () => heading, querySelectorAll: () => slots,
    };
  });
  const buttons = days.map((_, index) => ({
    current: index === selected ? 'date' : 'false',
    setAttribute(name, value) { assert.equal(name, 'aria-current'); this.current = value; },
  }));
  const handlers = new Map();
  const media = { matches: compact, addEventListener(name, callback) { handlers.set(name, callback); } };
  const picker = {
    querySelector(selector) {
      if (selector === '.booking-action') return action;
      if (selector === '#booking-selected-time') return selection;
      if (selector === 'input[name="start"]:checked') return days.flatMap(day => day.slots).find(slot => slot.checked);
      assert.fail(`unexpected form selector ${selector}`);
    },
    querySelectorAll(selector) {
      if (selector === '.booking-day') return days;
      if (selector === '.booking-day-navigation > [aria-current]') return buttons;
      assert.fail(`unexpected week selector ${selector}`);
    },
    addEventListener(name, callback) { handlers.set(`form-${name}`, callback); },
  };
  vm.runInNewContext(script, {
    document: {
      querySelector: selector => selector === '.booking-calendar' ? { closest: () => picker } : null,
      querySelectorAll: () => [],
    },
    window: {
      matchMedia(query) { assert.equal(query, '(width < 52rem)'); return media; },
      addEventListener(name, callback) { handlers.set(name, callback); },
    },
  });
  return {
    days, buttons, action, selection,
    resize(matches) { media.matches = matches; handlers.get('change')(); },
    choose(index) {
      for (const [dayIndex, { slots }] of days.entries()) {
        for (const slot of slots) slot.checked = dayIndex === index;
      }
      handlers.get('form-change')?.();
    },
    restore() { handlers.get('pageshow')(); },
  };
}

test('phone picker exposes only the selected day and its bookable inputs', () => {
  const { days, buttons, action } = bookingWeek({ compact: true, selected: 2 });
  assert.deepEqual(days.map(day => day.hidden), [true, true, false]);
  assert.deepEqual(buttons.map(button => button.current), ['false', 'false', 'date']);
  assert.equal(days[0].slots[0].disabled, true);
  assert.equal(days[2].slots[0].disabled, false);
  assert.equal(action.hidden, false);
});

test('selected day with no availability shows its empty state without a reserve action', () => {
  const { days, action } = bookingWeek({ compact: true, selected: 1 });
  assert.deepEqual(days.map(day => day.hidden), [true, false, true]);
  assert.equal(action.hidden, true);
});

test('changing viewport preserves the chosen time and restores all days on desktop', () => {
  const week = bookingWeek({ compact: false, selected: 0 });
  assert.ok(week.days.every(day => !day.hidden));
  week.days[2].slots[0].checked = true;
  week.resize(true);
  assert.deepEqual(week.days.map(day => day.hidden), [true, true, false]);
  assert.equal(week.buttons[2].current, 'date');
  assert.equal(week.days[2].heading.id, 'booking-selected-day');
  assert.equal(week.days[2].slots[0].checked, true);
  assert.equal(week.days[2].slots[0].disabled, false);
  week.resize(false);
  assert.ok(week.days.every(day => !day.hidden));
  assert.equal(week.days[0].slots[0].disabled, false);
  assert.equal(week.days[2].slots[0].checked, true);
});

test('reserve action identifies the chosen day and time after changing or restoring a choice', () => {
  const week = bookingWeek({ compact: false, selected: 0 });
  assert.equal(week.selection.hidden, true);
  week.choose(0);
  assert.equal(week.selection.textContent, 'Friday 11 December, 16:30');
  assert.equal(week.selection.hidden, false);
  week.choose(2);
  assert.equal(week.selection.textContent, 'Sunday 13 December, 09:00');
  week.resize(true);
  assert.equal(week.selection.textContent, 'Sunday 13 December, 09:00');
  week.days[2].slots[0].checked = false;
  week.restore();
  assert.equal(week.selection.textContent, '');
  assert.equal(week.selection.hidden, true);
});
