// End-to-end coverage for theme switching (issue #131 item 3).
//
// The theme is the dashboard's only persistent user preference: applyTheme()
// writes data-theme on <html> and mirrors the state into the toggle's
// aria-pressed, aria-label, icon and visible label, and initThemeToggle()
// restores it from localStorage under a versioned key.
//
// These tests drive the shipped script.js through the harness, so a regression
// in any of those five coupled outputs fails here.

import { test, describe, afterEach } from 'node:test';
import assert from 'node:assert/strict';

import { DashboardPage } from './harness.mjs';

const THEME_KEY = 'nostr-theme-v2';

let page = null;

afterEach(() => {
  if (page) page.dispose();
  page = null;
});

function open(options) {
  page = new DashboardPage(options);
  return page;
}

function themeState(target) {
  const toggle = target.byId('theme-toggle');
  return {
    theme: target.document.documentElement.dataset.theme,
    pressed: toggle.getAttribute('aria-pressed'),
    label: toggle.getAttribute('aria-label'),
    icon: target.byId('theme-icon').className,
    text: target.byId('theme-toggle-label').textContent,
    stored: target.storage.getItem(THEME_KEY),
  };
}

describe('theme switching', () => {
  test('defaults to dark with no stored preference', () => {
    const target = open();
    const state = themeState(target);
    assert.equal(state.theme, 'dark');
    assert.equal(state.pressed, 'true');
    assert.equal(state.label, 'Switch to light mode');
    assert.equal(state.icon, 'fas fa-sun');
    assert.equal(state.text, 'Light');
    assert.equal(state.stored, null, 'a default must not be persisted until the user chooses');
  });

  test('clicking the toggle switches to light and persists the choice', () => {
    const target = open();
    target.click(target.byId('theme-toggle'));
    const state = themeState(target);
    assert.equal(state.theme, 'light');
    assert.equal(state.pressed, 'false');
    assert.equal(state.label, 'Switch to dark mode');
    assert.equal(state.icon, 'fas fa-moon');
    assert.equal(state.text, 'Dark');
    assert.equal(state.stored, 'light');
  });

  test('a second click returns to dark', () => {
    const target = open();
    const toggle = target.byId('theme-toggle');
    target.click(toggle).click(toggle);
    const state = themeState(target);
    assert.equal(state.theme, 'dark');
    assert.equal(state.stored, 'dark');
    assert.equal(state.pressed, 'true');
  });

  test('a stored light preference is restored on load', () => {
    const target = open({ storage: { [THEME_KEY]: 'light' } });
    const state = themeState(target);
    assert.equal(state.theme, 'light');
    assert.equal(state.text, 'Dark');
    assert.equal(state.pressed, 'false');
  });

  test('an unrecognised stored value falls back to dark', () => {
    const target = open({ storage: { [THEME_KEY]: 'solarized' } });
    assert.equal(themeState(target).theme, 'dark');
  });

  test('the toggle is a real button so keyboard and assistive tech can reach it', () => {
    const target = open();
    const toggle = target.byId('theme-toggle');
    assert.equal(toggle.tagName, 'BUTTON');
    assert.equal(toggle.getAttribute('type'), 'button');
    // aria-pressed must always be a concrete "true"/"false", never empty.
    assert.match(themeState(target).pressed, /^(true|false)$/);
  });
});