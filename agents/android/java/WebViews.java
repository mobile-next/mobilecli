package com.mobilenext.mobilecli;

import android.content.res.Resources;
import android.view.View;
import android.view.ViewGroup;
import android.webkit.WebView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;
import org.json.JSONTokener;

import java.util.List;
import java.util.function.Consumer;
import java.util.stream.Collectors;

class WebViews {

	private static final int MAX_DEPTH = 50;

	/* ── WebView lookup ──────────────────────────────────────────────────── */

	static WebView lookupWebView(String id) throws Exception {
		return AndroidBridge.getRootViews().stream()
			.flatMap(AndroidBridge::streamWebViews)
			.filter(v -> Integer.toHexString(System.identityHashCode(v)).equals(id))
			.findFirst()
			.orElseThrow(() -> new RpcException(RpcException.WEBVIEW_NOT_FOUND, "webview not found: " + id));
	}

	static WebView findWebViewById(String id) throws Exception {
		return AndroidBridge.runOnMainThread(() -> lookupWebView(id));
	}

	/* ── Navigation ──────────────────────────────────────────────────────── */

	static void webViewAction(String id, Consumer<WebView> action) throws Exception {
		AndroidBridge.runOnMainThread(() -> {
			action.accept(lookupWebView(id));
			return null;
		});
	}

	// Until a navigation replaces the page, the old one still answers as loaded, so
	// waitForLoadState needs to tell them apart: a new page does not have the mark.
	private static final String IS_OLD_PAGE = "window.__mobilecliOldPage";

	static void reload(WebView wv) {
		wv.evaluateJavascript(IS_OLD_PAGE + " = true", null);
		wv.reload();
	}

	static void loadUrl(WebView wv, String url) {
		// a jump to a #fragment and a url that runs a script stay on the same page
		wv.evaluateJavascript("(function() {" +
			"  var to = new URL(" + JSONObject.quote(url) + ");" +
			"  var isJump = to.href.includes('#') && to.href.split('#')[0] === location.href.split('#')[0];" +
			"  if (to.protocol !== 'javascript:' && !isJump) { " + IS_OLD_PAGE + " = true; }" +
			"})()", null);
		wv.loadUrl(url);
	}

	static Consumer<WebView> navAction(String method) {
		switch (method) {
			case "device.webview.reload":
				return WebViews::reload;
			case "device.webview.goBack":
				return WebView::goBack;
			default:
				return WebView::goForward;
		}
	}

	/* ── device.webview.waitForLoadState ─────────────────────────────────── */

	// how long a webview that still shows the old page must not be loading before its
	// navigation counts as over; it takes a moment to start
	private static final long NAVIGATION_OVER_AFTER_MS = 1000;

	// The old page is the one to stay on, so the next wait must not take it for an old
	// one. Navigations are started on the main thread too, so none comes in between.
	private static boolean stayOnPageIfIdle(WebView wv) {
		if (wv.getProgress() < 100) {
			return false;
		}
		wv.evaluateJavascript(IS_OLD_PAGE + " = false", null);
		return true;
	}

	static void waitForLoadState(WebView wv, String state, int timeoutMs) throws Exception {
		String isLoaded = "domcontentloaded".equals(state)
			? "document.readyState !== 'loading'"
			: "document.readyState === 'complete'";
		String js = isLoaded + " ? (" + IS_OLD_PAGE + " ? 'old' : 'loaded') : 'loading'";
		long deadline = System.currentTimeMillis() + timeoutMs;
		long lastLoadingAt = System.currentTimeMillis();
		while (true) {
			String page = "";
			try {
				page = AndroidBridge.evalJs(wv, js);
			} catch (AndroidBridge.PageReplacedException e) {
				// the navigation this waits for: ask the new page
			}
			if ("\"loaded\"".equals(page)) {
				return;
			}
			// a download, an empty answer, a failed request or a link to another app leaves
			// the old page in place
			boolean isIdleOnOldPage = "\"old\"".equals(page) && AndroidBridge.runOnMainThread(wv::getProgress) == 100;
			if (!isIdleOnOldPage) {
				lastLoadingAt = System.currentTimeMillis();
			} else if (System.currentTimeMillis() - lastLoadingAt >= NAVIGATION_OVER_AFTER_MS) {
				if (AndroidBridge.runOnMainThread(() -> stayOnPageIfIdle(wv))) {
					return;
				}
				lastLoadingAt = System.currentTimeMillis();
			}
			if (System.currentTimeMillis() >= deadline) {
				throw new Exception("waitForLoadState timed out waiting for '" + state + "'");
			}
			Thread.sleep(200);
		}
	}

	/* ── device.webview.evaluate ─────────────────────────────────────────── */

	private static long sEvalCounter = 0;

	// returned by the poll script when window.__mwEval is gone: a navigation
	// replaced the page after the expression ran, so its result can never arrive
	private static final String EVAL_PAGE_REPLACED = "__mwPageReplaced";

	static JSONObject evaluateExpression(WebView wv, String expression, JSONArray args) throws Exception {
		String argsJson = (args != null && args.length() > 0) ? args.toString() : "[]";
		// WebView.evaluateJavascript does not await promises — it would serialize a
		// returned Promise to "{}". So kick off the (possibly async) expression,
		// stash its awaited result on a window slot keyed by a token, then poll for
		// it. This makes async expressions (e.g. Playwright's injected expect())
		// resolve correctly instead of yielding an empty object.
		String token = "mw" + (sEvalCounter++);
		AndroidBridge.evalJs(wv, buildEvalScript(expression, argsJson, token));

		String outcomeJson = null;
		long deadline = System.currentTimeMillis() + 10_000;
		while (System.currentTimeMillis() < deadline) {
			String raw = AndroidBridge.evalJs(wv, buildPollScript(token));
			if (("\"" + EVAL_PAGE_REPLACED + "\"").equals(raw)) {
				throw new Exception("page navigated during evaluate, retry");
			}
			if (raw != null && !"null".equals(raw)) {
				Object tokenized = new JSONTokener(raw).nextValue();
				if (tokenized instanceof String) {
					outcomeJson = (String) tokenized;
				} else {
					outcomeJson = tokenized.toString();
				}
				break;
			}
			Thread.sleep(20);
		}
		if (outcomeJson == null) {
			throw new Exception("script execution timed out waiting for result");
		}
		JSONObject outcome = new JSONObject(outcomeJson);
		if (!outcome.optBoolean("ok", false)) {
			throw new Exception(outcome.optString("error", "script error"));
		}
		Object value = outcome.isNull("value") ? JSONObject.NULL : outcome.get("value");
		return new JSONObject().put("result", value);
	}

	private static String buildEvalScript(String expression, String argsJson, String token) {
		// Wrap bare expressions (no return / no statement separator / no block) so
		// callers can pass "document.title" instead of "return document.title".
		String trimmed = expression.trim();
		boolean looksLikeStatement = trimmed.startsWith("return ")
			|| trimmed.contains(";")
			|| trimmed.contains("\n")
			|| trimmed.startsWith("{");
		String body = looksLikeStatement ? trimmed : "return (" + trimmed + ")";
		// Embed body as a JSON string literal so new Function() compiles it at
		// runtime — this defers SyntaxErrors into the try block instead of
		// preventing the outer IIFE from parsing at all.
		String bodyJson = JSONObject.quote(body);
		// Promise.resolve() handles both sync values and thenables uniformly, so a
		// returned promise is awaited before the result is serialized.
		// .then().catch() chains so exceptions thrown inside the success handler are
		// forwarded to the rejection handler. Each JSON.stringify is also wrapped in
		// its own try/catch so serialization failures never leave the slot unwritten.
		return "(function() {" +
			"  window.__mwEval = window.__mwEval || {};" +
			"  var __args = " + argsJson + ";" +
			"  try {" +
			"    var __f = new Function(" + bodyJson + ");" +
			"    var __r = __f.apply(null, __args);" +
			"    Promise.resolve(__r).then(function(v) {" +
			"      try { window.__mwEval['" + token + "'] = JSON.stringify({ ok: true, value: (v === undefined ? null : v) }); }" +
			"      catch(e) { window.__mwEval['" + token + "'] = JSON.stringify({ ok: false, error: (e && e.message) || String(e) }); }" +
			"    }).catch(function(e) {" +
			"      try { window.__mwEval['" + token + "'] = JSON.stringify({ ok: false, error: (e && e.message) || String(e) }); }" +
			"      catch(e2) { window.__mwEval['" + token + "'] = '{\"ok\":false,\"error\":\"serialization error\"}'; }" +
			"    });" +
			"  } catch(e) {" +
			"    try { window.__mwEval['" + token + "'] = JSON.stringify({ ok: false, error: (e && e.message) || String(e) }); }" +
			"    catch(e2) { window.__mwEval['" + token + "'] = '{\"ok\":false,\"error\":\"serialization error\"}'; }" +
			"  }" +
			"})()";
	}

	// Read and clear the stored result for a token; returns null until it's ready,
	// or EVAL_PAGE_REPLACED when a navigation has dropped the result slot.
	private static String buildPollScript(String token) {
		return "(function() {" +
			"  var m = window.__mwEval;" +
			"  if (!m) { return '" + EVAL_PAGE_REPLACED + "'; }" +
			"  var r = m['" + token + "'];" +
			"  if (r === undefined) { return null; }" +
			"  delete m['" + token + "'];" +
			"  return r;" +
			"})()";
	}

	/* ── device.dump.ui ──────────────────────────────────────────────────── */

	static JSONArray dumpUi() throws Exception {
		return AndroidBridge.runOnMainThread(() -> {
			List<View> roots = AndroidBridge.getRootViews();
			JSONArray arr = new JSONArray();
			for (View root : roots) {
				arr.put(viewToJson(root, 0));
			}
			return arr;
		});
	}

	private static JSONObject viewToJson(View view, int depth) throws Exception {
		JSONObject obj = new JSONObject();
		obj.put("type", view.getClass().getName());

		int id = view.getId();
		if (id != View.NO_ID) {
			try {
				Resources res = view.getResources();
				obj.put("label", res.getResourceEntryName(id));
				obj.put("identifier", res.getResourceName(id));
			} catch (Exception ignored) {
			}
		}

		if (view instanceof TextView) {
			CharSequence cs = ((TextView) view).getText();
			if (cs != null && cs.length() > 0) {
				obj.put("text", cs.toString());
			}
		}

		int[] loc = new int[2];
		view.getLocationOnScreen(loc);
		JSONObject rect = new JSONObject();
		rect.put("x", loc[0]);
		rect.put("y", loc[1]);
		rect.put("width", view.getWidth());
		rect.put("height", view.getHeight());
		obj.put("rect", rect);

		if (depth < MAX_DEPTH && view instanceof ViewGroup) {
			ViewGroup vg = (ViewGroup) view;
			int n = vg.getChildCount();
			if (n > 0) {
				JSONArray children = new JSONArray();
				for (int i = 0; i < n; i++) {
					children.put(viewToJson(vg.getChildAt(i), depth + 1));
				}
				obj.put("children", children);
			}
		}

		return obj;
	}

	/* ── device.webview.list ─────────────────────────────────────────────── */

	static JSONArray listWebViews() throws Exception {
		return AndroidBridge.runOnMainThread(() -> {
			List<WebView> found = AndroidBridge.getRootViews().stream()
				.flatMap(AndroidBridge::streamWebViews)
				.collect(Collectors.toList());
			JSONArray arr = new JSONArray();
			for (WebView wv : found) {
				arr.put(webViewToJson(wv));
			}
			return arr;
		});
	}

	private static JSONObject webViewToJson(WebView wv) throws Exception {
		String pkg = AndroidBridge.getPackageName();
		String id = Integer.toHexString(System.identityHashCode(wv));
		int[] loc = new int[2];
		wv.getLocationOnScreen(loc);
		int w = wv.getWidth(), h = wv.getHeight();

		JSONObject bounds = new JSONObject();
		bounds.put("x", loc[0]);
		bounds.put("y", loc[1]);
		bounds.put("width", w);
		bounds.put("height", h);

		return new JSONObject()
			.put("id", id)
			.put("url", wv.getUrl() != null ? wv.getUrl() : "")
			.put("title", wv.getTitle() != null ? wv.getTitle() : "")
			.put("bundleId", pkg)
			.put("processName", pkg)
			.put("bounds", bounds)
			.put("isVisible", w > 0 && h > 0 && isOnScreen(wv));
	}

	// A screen left in the back stack keeps its webview alive and laid out, so
	// its size alone does not tell whether anyone can see it.
	private static boolean isOnScreen(WebView wv) {
		return wv.isShown() && wv.getWindowVisibility() == View.VISIBLE;
	}
}
