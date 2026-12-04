// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

#ifndef PORTKILL_COCOA_DARWIN_H
#define PORTKILL_COCOA_DARWIN_H

#include <stdint.h>

typedef struct PKHost PKHost;

// Lifecycle
PKHost *pk_host_create(const char *html, const void *icon_png, int icon_len, int initial_autostart);
void pk_host_run(PKHost *host);
void pk_host_quit(PKHost *host);
void pk_host_destroy(PKHost *host);

// Window visibility & JS evaluation
void pk_host_show(PKHost *host);
void pk_host_hide(PKHost *host);
void pk_host_set_pinned(PKHost *host, int pinned);
void pk_host_set_collapsed(PKHost *host, int collapsed);
void pk_host_start_drag(PKHost *host);
void pk_host_eval_js(PKHost *host, const char *js);

// Tray menu & tooltip updates
void pk_host_set_tooltip(PKHost *host, const char *tooltip);
void pk_host_set_autostart_checked(PKHost *host, int checked);

// Global hotkey (Carbon)
int pk_host_register_hotkey(PKHost *host, uint32_t key_code, uint32_t modifiers);
void pk_host_unregister_hotkey(PKHost *host);

// Go callbacks exported from window_darwin.go
extern void pkGoOnJSMessage(int64_t reqID, char *method, char *argsJSON);
extern void pkGoOnTrayLeftClick(void);
extern void pkGoOnMenuOpen(void);
extern void pkGoOnMenuOpenTUI(void);
extern void pkGoOnMenuToggleAutostart(int nextEnabled);
extern void pkGoOnMenuQuit(void);
extern void pkGoOnWindowResignKey(void);
extern void pkGoOnHotkeyPressed(void);

#endif // PORTKILL_COCOA_DARWIN_H
