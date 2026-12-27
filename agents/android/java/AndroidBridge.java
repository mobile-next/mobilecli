package com.mobilenext.mobilecli;

import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.view.ViewGroup;
import android.webkit.WebView;

import java.lang.reflect.Field;
import java.util.List;
import java.util.concurrent.Callable;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.stream.IntStream;
import java.util.stream.Stream;

class AndroidBridge {

	private static final long EVAL_TIMEOUT_MS = 10_000;
	// how long a script may take before checking whether its answer was lost
	private static final long EVAL_CHECK_EVERY_MS = 500;

	static Handler sMainHandler;

	private static String sPackageName;
	private static Field sMViewsField;
	private static Object sWmgInstance;

	static void init() {
		sMainHandler = new Handler(Looper.getMainLooper());
	}

	@SuppressWarnings("unchecked")
	static List<View> getRootViews() throws Exception {
		if (sMViewsField == null) {
			Class<?> wmgClass = Class.forName("android.view.WindowManagerGlobal");
			sMViewsField = wmgClass.getDeclaredField("mViews");
			sMViewsField.setAccessible(true);
			sWmgInstance = wmgClass.getMethod("getInstance").invoke(null);
		}
		return (List<View>) sMViewsField.get(sWmgInstance);
	}

	static String getPackageName() {
		if (sPackageName != null) {
			return sPackageName;
		}
		try {
			byte[] buf = new byte[256];
			java.io.FileInputStream fis = new java.io.FileInputStream("/proc/self/cmdline");
			int len = fis.read(buf);
			fis.close();
			int end = 0;
			while (end < len && buf[end] != 0 && buf[end] != ':') {
				end++;
			}
			sPackageName = new String(buf, 0, end).trim();
			return sPackageName;
		} catch (Exception e) {
			return "unknown";
		}
	}

	static Stream<WebView> streamWebViews(View view) {
		if (view instanceof WebView) {
			return Stream.of((WebView) view);
		} else if (view instanceof ViewGroup) {
			ViewGroup vg = (ViewGroup) view;
			return IntStream.range(0, vg.getChildCount())
				.mapToObj(vg::getChildAt)
				.flatMap(AndroidBridge::streamWebViews);
		}
		return Stream.empty();
	}

	@SuppressWarnings("unchecked")
	static <T> T runOnMainThread(Callable<T> task) throws Exception {
		if (Looper.myLooper() == Looper.getMainLooper()) {
			return task.call();
		}
		Object[] result = {null};
		Exception[] err = {null};
		CountDownLatch latch = new CountDownLatch(1);
		sMainHandler.post(() -> {
			try {
				result[0] = task.call();
			} catch (Exception e) {
				err[0] = e;
			} finally {
				latch.countDown();
			}
		});
		if (!latch.await(5, TimeUnit.SECONDS)) {
			throw new Exception("timed out");
		}
		if (err[0] != null) {
			throw err[0];
		}
		return (T) result[0];
	}

	/** The page was replaced by a navigation before it answered a script. */
	static class PageReplacedException extends Exception {
		private static final long serialVersionUID = 1L;

		PageReplacedException() {
			super("page navigated during evaluate, retry");
		}
	}

	// WebView drops the answer to a script when a navigation replaces the page
	// first, and never says so. Scripts are answered in order, so a later one that
	// is answered while this one is not means that this answer is lost.
	static String evalJs(WebView wv, String script) throws Exception {
		long deadline = System.currentTimeMillis() + EVAL_TIMEOUT_MS;
		CompletableFuture<String> answer = startJs(wv, script);
		while (!isAnsweredWithin(answer, EVAL_CHECK_EVERY_MS)) {
			if (System.currentTimeMillis() >= deadline) {
				throw new Exception("evaluateJavascript timed out");
			}
			if (isAnsweredWithin(startJs(wv, "1"), EVAL_CHECK_EVERY_MS) && !answer.isDone()) {
				throw new PageReplacedException();
			}
		}
		return answer.get();
	}

	private static CompletableFuture<String> startJs(WebView wv, String script) {
		CompletableFuture<String> answer = new CompletableFuture<>();
		sMainHandler.post(() -> wv.evaluateJavascript(script, answer::complete));
		return answer;
	}

	private static boolean isAnsweredWithin(CompletableFuture<String> answer, long timeoutMs) throws Exception {
		try {
			answer.get(timeoutMs, TimeUnit.MILLISECONDS);
			return true;
		} catch (TimeoutException e) {
			return false;
		}
	}
}
