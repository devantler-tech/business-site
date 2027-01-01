import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import vm from 'node:vm';

const asset = readFileSync(new URL('../server/internal/identity/web/portal.js', import.meta.url), 'utf8');

function accessDialogsFixture() {
  let focused;
  const closeEvents = [];
  const element = (properties = {}) => Object.assign(new EventTarget(), {
    focus() { focused = this; },
    ...properties,
  });
  const dialog = fields => element({
    open: false,
    querySelector: selector => fields[selector],
    showModal() { this.open = true; },
    close() {
      this.open = false;
      // The browser delivers the close event after clearing the open state.
      closeEvents.push(() => this.dispatchEvent(new Event('close')));
    },
  });
  const workspaceLink = element({ setAttribute() {} });
  const cancelWorkspace = element();
  const endAccess = { disabled: true };
  const form = element({
    matches: selector => selector === ':invalid' && confirmation.value === '',
    querySelector: selector => selector === 'button[type="submit"]' ? endAccess : null,
  });
  const confirmation = element({
    value: '',
    dataset: { match: 'Example workshop' },
    form,
    dispatchEvent(event) { return event.bubbles && form.dispatchEvent(event); },
  });
  const workspace = dialog({
    '[data-workspace-cancel]': cancelWorkspace,
    '[data-match]': confirmation,
  });
  const memberLinks = [
    { memberRemoval: 'first-member', memberName: 'First member' },
    { memberRemoval: 'second-member', memberName: 'Second member' },
  ].map(dataset => element({ dataset, setAttribute() {} }));
  const memberSubject = { value: '' };
  const memberTarget = { textContent: '' };
  const removeMember = element({ disabled: true });
  const keepMember = element();
  const member = dialog({
    '[name="subject"]': memberSubject,
    '[data-member-removal-target]': memberTarget,
    'button[type="submit"]': removeMember,
    '[data-member-removal-cancel]': keepMember,
  });
  const document = {
    querySelector: selector => ({
      '[data-workspace-close]': workspaceLink,
      '#close-workspace-dialog': workspace,
      '#remove-member-dialog': member,
    })[selector],
    querySelectorAll: selector => ({
      '[data-match]': [confirmation],
      '[data-member-removal]': memberLinks,
    })[selector] ?? [],
  };
  vm.runInNewContext(asset, { document, Event, window: new EventTarget() });
  return {
    workspaceLink, workspace, cancelWorkspace, confirmation, endAccess,
    memberLinks, member, memberSubject, memberTarget, removeMember, keepMember,
    click: target => target.dispatchEvent(Object.assign(new Event('click', { cancelable: true }), { button: 0 })),
    typeWorkspaceName(value) {
      confirmation.focus();
      confirmation.value = value;
      confirmation.dispatchEvent(new Event('input', { bubbles: true }));
    },
    deliverClose: () => closeEvents.shift()(),
    focused: () => focused,
  };
}

test('a late close event leaves the reopened workspace confirmation active', () => {
  const page = accessDialogsFixture();
  page.click(page.workspaceLink);
  page.typeWorkspaceName('Example workshop');
  page.click(page.cancelWorkspace);
  page.click(page.workspaceLink);
  assert.equal(page.confirmation.value, '');
  assert.equal(page.endAccess.disabled, true);
  page.typeWorkspaceName('Example workshop');
  assert.equal(page.endAccess.disabled, false);

  page.deliverClose();
  assert.equal(page.workspace.open, true);
  assert.equal(page.confirmation.value, 'Example workshop');
  assert.equal(page.endAccess.disabled, false);
  assert.equal(page.focused(), page.confirmation);

  page.click(page.cancelWorkspace);
  page.deliverClose();
  assert.equal(page.confirmation.value, '');
  assert.equal(page.endAccess.disabled, true);
  assert.equal(page.focused(), page.workspaceLink);
});

test('a late close event leaves the newly selected member active', () => {
  const page = accessDialogsFixture();
  const [first, second] = page.memberLinks;
  page.click(first);
  page.click(page.keepMember);
  page.click(second);
  page.removeMember.focus();

  page.deliverClose();
  assert.equal(page.member.open, true);
  assert.equal(page.memberSubject.value, 'second-member');
  assert.equal(page.memberTarget.textContent, 'Second member');
  assert.equal(page.removeMember.disabled, false);
  assert.equal(page.focused(), page.removeMember);

  page.click(page.keepMember);
  page.deliverClose();
  assert.equal(page.memberSubject.value, '');
  assert.equal(page.memberTarget.textContent, '');
  assert.equal(page.removeMember.disabled, true);
  assert.equal(page.focused(), second);
});

function workspaceDialogFixture(supported) {
  const windowEvents = new Map();
  const cancelEvents = new Map();
  const triggerEvents = new Map();
  const attributes = new Map();
  let opened = false;
  let focused = '';
  const input = { focus: () => { focused = 'name'; } };
  const cancel = { addEventListener: (name, handler) => cancelEvents.set(name, handler) };
  const trigger = {
    form: { addEventListener: (name, handler) => triggerEvents.set(name, handler) },
    focus: () => { focused = 'trigger'; },
    setAttribute: (name, value) => attributes.set(name, value),
  };
  const dialog = {
    showModal: supported ? () => { opened = true; } : undefined,
    close: () => {
      opened = false;
      windowEvents.get('close')();
    },
    querySelector: selector => selector === '[name="display_name"]' ? input : cancel,
    addEventListener: (name, handler) => windowEvents.set(name, handler),
  };
  const document = {
    querySelector: selector => ({
      '[data-workspace-create]': trigger,
      '#create-workspace-dialog': dialog,
    })[selector],
    querySelectorAll: () => [],
  };
  vm.runInNewContext(asset, { document });
  function dispatch(events, name) {
    let prevented = false;
    events.get(name)?.({ preventDefault: () => { prevented = true; } });
    return prevented;
  }
  return {
    open: () => dispatch(triggerEvents, 'submit'),
    cancel: () => dispatch(cancelEvents, 'click'),
    state: () => ({ opened, focused, popup: attributes.get('aria-haspopup') }),
  };
}

test('the creation control opens one modal and returns focus after cancellation', () => {
  const page = workspaceDialogFixture(true);
  assert.equal(page.open(), true);
  assert.deepEqual(page.state(), { opened: true, focused: 'name', popup: 'dialog' });
  page.cancel();
  assert.deepEqual(page.state(), { opened: false, focused: 'trigger', popup: 'dialog' });
});

test('a browser without native dialog support keeps the server form link', () => {
  const page = workspaceDialogFixture(false);
  assert.equal(page.open(), false);
  assert.deepEqual(page.state(), { opened: false, focused: '', popup: undefined });
});

function accountDeletionFixture(supported) {
  let focused = '';
  const attributes = new Map();
  const trigger = Object.assign(new EventTarget(), {
    setAttribute: (name, value) => attributes.set(name, value),
    focus: () => { focused = 'trigger'; },
  });
  const cancel = Object.assign(new EventTarget(), { focus: () => { focused = 'cancel'; } });
  const submit = { disabled: false };
  const form = Object.assign(new EventTarget(), {
    querySelector: () => submit,
    matches: () => false,
    reset: () => { confirmation.value = ''; },
  });
  const confirmation = { value: '', dataset: { match: 'DELETE' }, form };
  const dialog = Object.assign(new EventTarget(), {
    open: false,
    hidden: true,
    showModal: supported ? () => { dialog.open = true; } : undefined,
    close: () => {
      dialog.open = false;
      dialog.dispatchEvent(new Event('close'));
    },
    querySelector: selector => ({ 'form': form, '[data-customer-account-delete-cancel]': cancel })[selector],
  });
  const document = {
    querySelector: selector => ({
      '[data-customer-account-delete]': trigger,
      '#customer-account-delete-dialog': dialog,
    })[selector],
    querySelectorAll: selector => selector === '[data-match]' ? [confirmation] : [],
  };
  vm.runInNewContext(asset, { document, window: new EventTarget(), Event });
  function click(target, modifiers) {
    const event = Object.assign(new Event('click', { cancelable: true }), { button: 0, ...modifiers });
    return !target.dispatchEvent(event);
  }
  return {
    open: modifiers => click(trigger, modifiers),
    cancel: () => click(cancel),
    close: () => dialog.close(),
    deferClose: () => {
      dialog.open = false;
      return () => dialog.dispatchEvent(new Event('close'));
    },
    isHidden: () => dialog.hidden,
    type: value => {
      confirmation.value = value;
      form.dispatchEvent(new Event('input'));
    },
    state: () => ({ opened: dialog.open, focused, value: confirmation.value, disabled: submit.disabled, popup: attributes.get('aria-haspopup') }),
  };
}

test('account deletion opens the dialog, then clears confirmation and restores focus on close', () => {
  const page = accountDeletionFixture(true);
  page.type('DELETE');
  assert.equal(page.open(), true);
  assert.deepEqual(page.state(), { opened: true, focused: 'cancel', value: '', disabled: true, popup: 'dialog' });
  page.type('DELETE');
  assert.equal(page.state().disabled, false);
  page.cancel();
  assert.deepEqual(page.state(), { opened: false, focused: 'trigger', value: '', disabled: true, popup: 'dialog' });
  assert.equal(page.open(), true);
  page.type('DELETE');
  page.close();
  assert.deepEqual(page.state(), { opened: false, focused: 'trigger', value: '', disabled: true, popup: 'dialog' });
});

test('a late close event leaves a newly reopened account deletion dialog visible', () => {
  const page = accountDeletionFixture(true);
  assert.equal(page.open(), true);
  const deliverClose = page.deferClose();
  assert.equal(page.open(), true);
  page.type('DELETE');
  deliverClose();
  assert.equal(page.isHidden(), false);
  assert.deepEqual(page.state(), { opened: true, focused: 'cancel', value: 'DELETE', disabled: false, popup: 'dialog' });
});

test('account deletion leaves the confirmation link usable without dialog support and for a modified click', () => {
  const page = accountDeletionFixture(false);
  assert.equal(page.open(), false);
  assert.equal(page.state().popup, undefined);
  const enhanced = accountDeletionFixture(true);
  assert.equal(enhanced.open({ ctrlKey: true }), false);
  assert.equal(enhanced.state().opened, false);
});
