/* SPDX-FileCopyrightText: 2025 Topias Silfverhuth
   SPDX-License-Identifier: MIT */

(function () {
    "use strict";

    var root = document.documentElement;
    var SERIES_VARS = ["--s1", "--s2", "--s3", "--s4", "--s5"];
    var THEME_COLORS = { light: "#f4f2ec", dark: "#0e1211" };
    var ANALYSIS_PASSWORD_KEY = "analysisPassword";

    function readStorage(storage, key) {
        try { return storage.getItem(key); } catch (_) { return null; }
    }

    function writeStorage(storage, key, value) {
        try { storage.setItem(key, value); } catch (_) {}
    }

    function removeStorage(storage, key) {
        try { storage.removeItem(key); } catch (_) {}
    }

    function syncThemeMeta(theme) {
        var meta = document.querySelector('meta[name="theme-color"]');
        if (meta) {
            meta.setAttribute("content", THEME_COLORS[theme] || THEME_COLORS.dark);
        }
    }

    function setTheme(theme) {
        root.dataset.theme = theme;
        writeStorage(localStorage, "theme", theme);
        syncThemeMeta(theme);
        window.dispatchEvent(new CustomEvent("themechange", { detail: { theme: theme } }));
    }

    function syncRailButton(btn) {
        if (!btn) {
            return;
        }
        var label = root.classList.contains("rail-collapsed")
            ? "Expand sidebar"
            : "Collapse sidebar";
        btn.setAttribute("aria-label", label);
        btn.setAttribute("title", label);
    }

    function toggleRail() {
        var collapsed = root.classList.toggle("rail-collapsed");
        writeStorage(localStorage, "railCollapsed", String(collapsed));
        syncRailButton(document.getElementById("rail-btn"));
        window.dispatchEvent(new CustomEvent("railtoggle"));
    }

    function parseJsonResponse(res) {
        return res.text().then(function (text) {
            var body = {};
            if (text) {
                try { body = JSON.parse(text); } catch (_) {}
            }
            return { ok: res.ok, status: res.status, body: body };
        });
    }

    function bindAnalysisPanel() {
        var form = document.getElementById("insight-form");
        var range = document.getElementById("insight-range");
        var passwordField = document.getElementById("insight-password");
        var btn = document.getElementById("insight-run");
        var result = document.getElementById("insight-result");
        var note = document.getElementById("insight-note");
        if (!form || !range || !passwordField || !btn || !result || !note || form.dataset.bound) {
            return;
        }
        form.dataset.bound = "1";

        var idleLabel = btn.textContent.trim();
        var saved = readStorage(sessionStorage, ANALYSIS_PASSWORD_KEY);
        if (saved) {
            passwordField.value = saved;
        }

        range.addEventListener("change", function () {
            note.textContent = range.selectedOptions[0].dataset.note;
        });

        function usesSession() {
            return Boolean(form.dataset.csrfToken);
        }

        function requirePassword() {
            delete form.dataset.csrfToken;
            passwordField.hidden = false;
            passwordField.value = "";
            removeStorage(sessionStorage, ANALYSIS_PASSWORD_KEY);
            passwordField.focus();
        }

        function showMessage(text, isError) {
            result.hidden = false;
            result.innerHTML = "";
            var p = document.createElement("p");
            p.textContent = text;
            if (isError) {
                p.className = "insight-error";
            }
            result.appendChild(p);
        }

        function showAnalysis(data) {
            result.hidden = false;
            result.innerHTML = "";
            if (data.deviation) {
                var flag = document.createElement("div");
                flag.className = "insight-flag";
                flag.textContent = "Unusual";
                result.appendChild(flag);
            }
            var p = document.createElement("p");
            p.textContent = data.analysis;
            result.appendChild(p);
        }

        form.addEventListener("submit", function (event) {
            event.preventDefault();
            if (btn.disabled) {
                return;
            }

            var headers = {};
            var body = null;
            var password = passwordField.value;
            if (usesSession()) {
                headers["X-CSRF-Token"] = form.dataset.csrfToken;
            } else if (!password) {
                passwordField.focus();
                return;
            } else {
                body = new URLSearchParams({ password: password });
            }

            var query = new URLSearchParams({ window: range.value });

            passwordField.blur();
            btn.disabled = true;
            btn.textContent = "Analyzing…";

            fetch(form.dataset.url + "?" + query.toString(), {
                method: "POST",
                headers: headers,
                body: body,
                credentials: "same-origin"
            })
                .then(parseJsonResponse)
                .then(function (r) {
                    if (r.status === 401) {
                        showMessage(
                            usesSession() ? "Session expired. Enter the password." : "Wrong password.",
                            true
                        );
                        requirePassword();
                        return;
                    }
                    if (!usesSession()) {
                        writeStorage(sessionStorage, ANALYSIS_PASSWORD_KEY, password);
                    }
                    if (r.ok && r.body.status === "success" && r.body.data) {
                        showAnalysis(r.body.data);
                    } else {
                        showMessage(r.body.message || "Analysis failed.", true);
                    }
                })
                .catch(function () {
                    showMessage("Could not reach the server.", true);
                })
                .finally(function () {
                    btn.disabled = false;
                    btn.textContent = idleLabel;
                    if (!result.hidden) {
                        result.scrollIntoView({ block: "nearest", behavior: "smooth" });
                    }
                });
        });
    }

    function bind() {
        syncThemeMeta(root.dataset.theme || "dark");

        var themeBtn = document.getElementById("theme-btn");
        if (themeBtn && !themeBtn.dataset.bound) {
            themeBtn.dataset.bound = "1";
            themeBtn.addEventListener("click", function () {
                setTheme(root.dataset.theme === "light" ? "dark" : "light");
            });
        }

        var railBtn = document.getElementById("rail-btn");
        syncRailButton(railBtn);
        if (railBtn && !railBtn.dataset.bound) {
            railBtn.dataset.bound = "1";
            railBtn.addEventListener("click", toggleRail);
        }

        bindAnalysisPanel();
    }

    window.seriesVars = SERIES_VARS;
    window.seriesIndex = function (mac) {
        var hash = 0;
        for (var i = 0; i < mac.length; i++) {
            hash = (hash * 31 + mac.charCodeAt(i)) >>> 0;
        }
        return hash % SERIES_VARS.length;
    };
    window.cssVar = function (name) {
        return getComputedStyle(root).getPropertyValue(name).trim();
    };

    bind();
    document.addEventListener("DOMContentLoaded", bind);
    document.addEventListener("turbo:load", bind);
})();
