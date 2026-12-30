package com.mobilenext.mobilecli;

import android.app.UiAutomation;
import android.graphics.Rect;
import android.os.Build;
import android.util.Log;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.accessibility.AccessibilityWindowInfo;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Iterator;
import java.util.List;
import java.util.concurrent.TimeoutException;

/** Serializes every accessibility window's node tree to the devicekit JSON shape. */
class UiTreeSerializer {

	private static final String TAG = "UiTreeSerializer";

	private static final String SYSTEM_UI_PACKAGE = "com.android.systemui";

	// The UI must be quiet for this long before waitForIdle returns, bounded by
	// the caller-supplied global timeout. Mirrors UiDevice.waitForIdle semantics.
	private static final long IDLE_WINDOW_MS = 500;

	// How a node read prefetches the nodes below it, API 33+. The default is
	// interruptible: the app stops a batch as soon as its UI thread has other
	// work, so a walk falls back to one binder round trip per node. Depth first
	// is the order nodeToJson walks in, so each batch of up to 50 nodes is the
	// next 50 it reads. Measured on a Pixel 9 emulator (API 37), median walk of
	// the WebdriverIO demo app (51 nodes): 30-37 ms with the default, 4-6 ms
	// with this; Settings (155 nodes): 108-119 ms against 56-64 ms.
	private static final int PREFETCH_STRATEGY = AccessibilityNodeInfo.FLAG_PREFETCH_DESCENDANTS_DEPTH_FIRST
			| AccessibilityNodeInfo.FLAG_PREFETCH_UNINTERRUPTIBLE;

	private static boolean canChoosePrefetch() {
		return Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU;
	}

	@SuppressWarnings("deprecation") // recycle() is a no-op on API 33+, still frees pools below
	static JSONObject dump(UiAutomation automation, long waitUntilIdle, boolean full) throws Exception {
		if (waitUntilIdle > 0) {
			// Best-effort settle: waitForIdle throws when the UI never goes idle
			// (animations, video, spinners). Dump the current state regardless.
			try {
				automation.waitForIdle(IDLE_WINDOW_MS, waitUntilIdle);
			} catch (TimeoutException e) {
				Log.w(TAG, "UI not idle within " + waitUntilIdle + "ms; dumping current state");
			}
		}

		List<AccessibilityNodeInfo> roots = collectRoots(automation, full);
		try {
			JSONArray array = new JSONArray();
			for (AccessibilityNodeInfo root : roots) {
				array.put(nodeToJson(root, 0));
			}
			return new JSONObject().put("hierarchy", array);
		} finally {
			for (AccessibilityNodeInfo root : roots) root.recycle();
		}
	}

	/**
	 * The roots of the windows a dump walks, from a fresh tree: without the soft
	 * keyboard and the System UI beside an app, unless full. The caller recycles them.
	 */
	@SuppressWarnings("deprecation") // recycle() is a no-op on API 33+, still frees pools below
	static List<AccessibilityNodeInfo> collectRoots(UiAutomation automation, boolean full) {
		clearNodeCache(automation);

		List<AccessibilityNodeInfo> roots = new ArrayList<>();
		boolean activeWindowIsSystemUi = false;
		for (AccessibilityWindowInfo window : automation.getWindows()) {
			// The soft keyboard is noise for most callers: skip IME windows unless asked for a full dump.
			if (!full && window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD) {
				window.recycle();
				continue;
			}
			AccessibilityNodeInfo root = canChoosePrefetch() ? window.getRoot(PREFETCH_STRATEGY) : window.getRoot();
			boolean active = window.isActive();
			window.recycle();
			if (root == null) {
				continue;
			}
			if (active && isSystemUi(root)) {
				activeWindowIsSystemUi = true;
			}
			roots.add(root);
		}

		if (!full && !activeWindowIsSystemUi) {
			dropSystemUiBesideApps(roots);
		}

		// Windows can be present yet expose null roots (not queryable at the
		// moment of the dump). Fall back to the active window's root.
		if (roots.isEmpty()) {
			AccessibilityNodeInfo active = automation.getRootInActiveWindow();
			if (active != null) roots.add(active);
		}
		return roots;
	}

	/**
	 * A child, read with the prefetch strategy where the platform lets us choose it,
	 * and read again without it when that fails, as the dump does.
	 */
	static AccessibilityNodeInfo getChild(AccessibilityNodeInfo node, int index) {
		return readChild(node, index);
	}

	/**
	 * The package of the window with the input focus. "" when there is none, or
	 * when its app is too busy to answer: another window must not stand in for it,
	 * or the host would take that window's app for the one in front.
	 */
	@SuppressWarnings("deprecation") // recycle() is a no-op on API 33+, still frees pools below
	static String foregroundPackage(UiAutomation automation) {
		clearNodeCache(automation);

		String packageName = "";
		for (AccessibilityWindowInfo window : automation.getWindows()) {
			AccessibilityNodeInfo root = window.isFocused() ? window.getRoot() : null;
			window.recycle();
			if (root != null) {
				packageName = str(root.getPackageName());
				root.recycle();
			}
		}
		return packageName;
	}

	// The status bar clock ticks every second, so a dump with it never matches the
	// one before. It is only noise next to an app: on the lock screen, the
	// notification shade, or mid launch before the app has a window, System UI is
	// the screen itself and stays.
	@SuppressWarnings("deprecation") // recycle() is a no-op on API 33+, still frees pools below
	private static void dropSystemUiBesideApps(List<AccessibilityNodeInfo> roots) {
		boolean hasApp = false;
		for (AccessibilityNodeInfo root : roots) {
			if (!isSystemUi(root)) {
				hasApp = true;
				break;
			}
		}
		if (!hasApp) {
			return;
		}
		Iterator<AccessibilityNodeInfo> it = roots.iterator();
		while (it.hasNext()) {
			AccessibilityNodeInfo root = it.next();
			if (isSystemUi(root)) {
				root.recycle();
				it.remove();
			}
		}
	}

	// Status bar, navigation bar and notification shade all belong to System UI.
	private static boolean isSystemUi(AccessibilityNodeInfo root) {
		CharSequence packageName = root.getPackageName();
		return packageName != null && SYSTEM_UI_PACKAGE.contentEquals(packageName);
	}

	// This connection is long-lived, so node reads are served from the framework's
	// accessibility cache. A walk that races a content change (a Compose LazyRow
	// swapping placeholders for items) can re-cache the old subtree after the
	// invalidating event, leaving it stale for good. Always walk a fresh tree.
	private static void clearNodeCache(UiAutomation automation) {
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
			automation.clearCache();
			return;
		}
		try {
			Class<?> client = Class.forName("android.view.accessibility.AccessibilityInteractionClient");
			Object instance = client.getMethod("getInstance").invoke(null);
			if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
				// Android 13 made the cache per-connection, a release before
				// UiAutomation.clearCache() became public.
				Object connectionId = UiAutomation.class.getMethod("getConnectionId").invoke(automation);
				client.getMethod("clearCache", int.class).invoke(instance, connectionId);
				return;
			}
			client.getMethod("clearCache").invoke(instance);
		} catch (ReflectiveOperationException e) {
			Log.w(TAG, "could not clear the accessibility cache; the dump may be stale", e);
		}
	}

	// RangeInfo.RANGE_TYPE_INDETERMINATE, added in API 36; we compile against 35
	private static final int RANGE_TYPE_INDETERMINATE = 3;

	// An indeterminate progress bar has no position, and JSONObject.put throws on
	// NaN or infinity, which would abort the whole dump.
	static boolean hasPosition(AccessibilityNodeInfo.RangeInfo range) {
		if (range == null || range.getType() == RANGE_TYPE_INDETERMINATE) {
			return false;
		}
		return isFinite(range.getMin()) && isFinite(range.getMax()) && isFinite(range.getCurrent());
	}

	private static boolean isFinite(float value) {
		return !Float.isNaN(value) && !Float.isInfinite(value);
	}

	// via Float.toString so 0.1f is sent as 0.1, not 0.10000000149011612
	private static double exact(float value) {
		return Double.parseDouble(Float.toString(value));
	}

	private static String str(CharSequence cs) {
		return cs == null ? "" : cs.toString();
	}

	@SuppressWarnings("deprecation")
	private static JSONObject nodeToJson(AccessibilityNodeInfo node, int index) throws Exception {
		JSONObject obj = attributesToJson(node, index);
		JSONArray children = new JSONArray();
		for (int i = 0; i < node.getChildCount(); i++) {
			AccessibilityNodeInfo child = readChild(node, i);
			if (child == null) continue;
			try {
				children.put(nodeToJson(child, i));
			} finally {
				child.recycle();
			}
		}
		if (children.length() > 0) {
			obj.put("children", children);
		}
		return obj;
	}

	// attributesToJson is one node as the dump lists it, without its children.
	static JSONObject attributesToJson(AccessibilityNodeInfo node, int index) throws Exception {
		Rect bounds = new Rect();
		node.getBoundsInScreen(bounds);

		// When a field is empty, getText() returns the hint. Separate the two:
		// empty text for an empty field, and the hint as its own attribute.
		String rawText = str(node.getText());
		String hintText = str(node.getHintText());
		boolean showingHint = node.isShowingHintText();
		String text = showingHint ? "" : rawText;
		String hint = !hintText.isEmpty() ? hintText : (showingHint ? rawText : "");

		JSONObject obj = new JSONObject()
				.put("index", index)
				.put("class", str(node.getClassName()))
				.put("package", str(node.getPackageName()))
				.put("text", text)
				.put("hint", hint)
				.put("content-desc", str(node.getContentDescription()))
				.put("resource-id", node.getViewIdResourceName() == null ? "" : node.getViewIdResourceName())
				.put("checkable", node.isCheckable())
				.put("checked", node.isChecked())
				.put("clickable", node.isClickable())
				.put("enabled", node.isEnabled())
				.put("focusable", node.isFocusable())
				.put("focused", node.isFocused())
				.put("scrollable", node.isScrollable())
				.put("long-clickable", node.isLongClickable())
				.put("password", node.isPassword())
				.put("selected", node.isSelected())
				.put("visible", node.isVisibleToUser())
				.put("editable", node.isEditable())
				.put("rect", new JSONObject()
						.put("x", bounds.left).put("y", bounds.top)
						.put("width", bounds.width()).put("height", bounds.height()));

		// A pane title names a window-like region: Material3 sets "Dialog" on an AlertDialog,
		// "Bottom Sheet" on a ModalBottomSheet. API 28+.
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
			obj.put("pane-title", str(node.getPaneTitle()));
		}

		// Sliders, progress bars and rating bars report their position here.
		AccessibilityNodeInfo.RangeInfo range = node.getRangeInfo();
		if (hasPosition(range)) {
			obj.put("range", new JSONObject()
					.put("min", exact(range.getMin()))
					.put("max", exact(range.getMax()))
					.put("current", exact(range.getCurrent())));
		}
		return obj;
	}

	private static AccessibilityNodeInfo readChild(AccessibilityNodeInfo node, int index) {
		if (canChoosePrefetch()) {
			try {
				return node.getChild(index, PREFETCH_STRATEGY);
			} catch (NullPointerException e) {
				// A vanished virtual child can produce a list containing null. On
				// debuggable builds the framework crashes while checking that list.
				// Retry just this child using the single-result path.
				Log.w(TAG, "Child prefetch failed, retrying with default flags", e);
			}
		}
		return node.getChild(index);
	}
}
