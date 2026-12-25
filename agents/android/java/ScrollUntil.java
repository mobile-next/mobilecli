package com.mobilenext.mobilecli;

import android.app.UiAutomation;
import android.graphics.Rect;
import android.os.Build;
import android.os.SystemClock;
import android.util.Log;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityNodeInfo;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.TimeoutException;

/**
 * device.io.scrollUntil: swipes until an element is on the screen, in one call.
 *
 * It looks for the element, and swipes when the element is not on the screen,
 * at most maxScrolls times. There is no look after the last swipe. The swipe is
 * the one device.io.swipe makes, over a line through the middle of the area,
 * over percent of it.
 *
 * The loop runs here, so a caller does not need a dump.ui and a swipe for every
 * step. A dump first waits for 500ms without any accessibility event; a look here
 * comes once no event came for SETTLE_MS. A swipe that brings no scroll event from
 * the window under the finger did not move the list: it is at its end.
 *
 * Two limits end the loop, also on a list that never ends: maxScrolls, and
 * timeout, which is checked before every swipe. Above MAX_SCROLLS and
 * MAX_TIMEOUT_MS a call is turned away: the server serves one request at a time,
 * so a loop that long would keep every other call waiting.
 *
 * params:
 *   strategy    "accessibility id" (content-desc), "id" (the whole resource id or
 *               its name), "class name" or "text"
 *   value       what the strategy matches
 *   index       which of the matching elements, 0 by default
 *   direction   the way the finger goes: up (default), down, left, right
 *   maxScrolls  the most swipes, 10 by default, at most MAX_SCROLLS
 *   percent     the part of the area to swipe over, 0.95 by default
 *   duration    of a swipe in ms, 1000 by default, as device.io.swipe
 *   hold        ms the finger stands still before it lifts, 0 by default. With
 *               about 200 it lifts without speed: the list does not fling on
 *               and moves as far as the finger did. duration plus hold is at
 *               most the limit of a gesture
 *   area        {x, y, width, height} to swipe in; by default the first
 *               android.widget.ScrollView that a dump lists
 *   stopAtEnd   stop once a swipe did not move the list, false by default
 *   timeout     ms the swipes may take together, 60000 by default, at most
 *               MAX_TIMEOUT_MS
 *
 * Matching, and which elements count, are those of a dump: only an element
 * that dump ui lists, and it is on the screen when it is visible to the user.
 *
 * result: {found, scrolls, endReached, matches, element?, noScrollArea?, timedOut?}
 *   scrolls       the swipes made
 *   endReached    a swipe did not move the list
 *   matches       the elements that matched in the last look
 *   element       the element that was found: class, text, content-desc,
 *                 resource-id and rect
 *   noScrollArea  no area was given and the screen has no ScrollView to swipe in
 */
class ScrollUntil {

	private static final String TAG = "ScrollUntil";

	private static final String STRATEGY_ACCESSIBILITY_ID = "accessibility id";
	private static final String STRATEGY_ID = "id";
	private static final String STRATEGY_CLASS_NAME = "class name";
	private static final String STRATEGY_TEXT = "text";

	private static final String DEFAULT_SCROLL_CLASS = "android.widget.ScrollView";

	private static final int DEFAULT_MAX_SCROLLS = 10;
	private static final double DEFAULT_PERCENT = 0.95;
	private static final int DEFAULT_DURATION_MS = 1000;
	private static final long DEFAULT_TIMEOUT_MS = 60_000;

	// The most a call may ask for. JsonRpcSocketServer serves one request at a
	// time, so a longer loop would stall every other call, screenshots included.
	static final int MAX_SCROLLS = 100;
	static final long MAX_TIMEOUT_MS = 300_000;

	// The screen is still once no accessibility event came for this long. A list
	// that moves sends a scroll event at most every 100ms. Measured on the demo
	// app and Settings, the element never moved after a look this waited for.
	private static final long SETTLE_MS = 200;

	// how long a settle may wait for the screen to be still, as a dump's wait
	private static final long SETTLE_TIMEOUT_MS = 2000;

	// a list that sent no scroll event by this long after the finger lifted did not move
	private static final long SCROLL_EVENT_TIMEOUT_MS = 300;

	/** What one look at the screen found. */
	private static class Look {
		// the match at the index, kept only when it is visible
		AccessibilityNodeInfo element;
		boolean visible;
		int matches;
		Rect scrollArea;
		// the windows, top first, as {id, bounds}
		final List<Object[]> windows = new ArrayList<>();
	}

	static JSONObject run(UiAutomation automation, JSONObject p) throws Exception {
		String strategy = JsonRpcSocketServer.requireStringParam(p, "strategy");
		String value = JsonRpcSocketServer.requireStringParam(p, "value");
		if (!STRATEGY_ACCESSIBILITY_ID.equals(strategy) && !STRATEGY_ID.equals(strategy)
				&& !STRATEGY_CLASS_NAME.equals(strategy) && !STRATEGY_TEXT.equals(strategy)) {
			throw new RpcException(RpcException.INVALID_PARAMS, "unknown strategy '" + strategy + "'");
		}
		int index = Math.max(0, p.optInt("index", 0));
		String direction = p.optString("direction", "up");
		int maxScrolls = p.optInt("maxScrolls", DEFAULT_MAX_SCROLLS);
		if (maxScrolls > MAX_SCROLLS) {
			throw new RpcException(RpcException.INVALID_PARAMS,
					"maxScrolls is " + maxScrolls + ", the limit is " + MAX_SCROLLS);
		}
		double percent = p.optDouble("percent", DEFAULT_PERCENT);
		if (Double.isNaN(percent) || percent < 0 || percent > 1) percent = DEFAULT_PERCENT;
		int durationMs = p.optInt("duration", DEFAULT_DURATION_MS);
		if (durationMs <= 0) durationMs = DEFAULT_DURATION_MS;
		int holdMs = Math.max(0, p.optInt("hold", 0));
		if ((long) durationMs + holdMs > Gestures.MAX_GESTURE_MS) {
			throw new RpcException(RpcException.INVALID_PARAMS, "a swipe is " + ((long) durationMs + holdMs)
					+ "ms with its hold, the limit is " + Gestures.MAX_GESTURE_MS + "ms");
		}
		boolean stopAtEnd = p.optBoolean("stopAtEnd", false);
		long timeoutMs = p.optLong("timeout", DEFAULT_TIMEOUT_MS);
		if (timeoutMs <= 0) timeoutMs = DEFAULT_TIMEOUT_MS;
		if (timeoutMs > MAX_TIMEOUT_MS) {
			throw new RpcException(RpcException.INVALID_PARAMS,
					"timeout is " + timeoutMs + "ms, the limit is " + MAX_TIMEOUT_MS + "ms");
		}
		Rect area = toRect(p.optJSONObject("area"));
		// turned away before the first swipe, not at it
		swipeLine(new Rect(0, 0, 1, 1), direction, percent);

		long start = SystemClock.uptimeMillis();
		boolean endReached = false;
		int matches = 0;
		int scrolls = 0;
		for (; scrolls < maxScrolls; scrolls++) {
			settle(automation);
			Look look = look(automation, strategy, value, index);
			matches = look.matches;
			if (look.visible) {
				return result(true, scrolls, endReached, matches, look.element);
			}
			if (stopAtEnd && endReached) {
				break;
			}
			if (SystemClock.uptimeMillis() - start > timeoutMs) {
				return result(false, scrolls, endReached, matches, null).put("timedOut", true);
			}

			Rect swipeArea = area != null ? area : look.scrollArea;
			if (swipeArea == null) {
				return result(false, scrolls, endReached, matches, null).put("noScrollArea", true);
			}
			int[] line = swipeLine(swipeArea, direction, percent);
			if (!swipe(automation, line, windowAt(look, line[0], line[1]), durationMs, holdMs)) {
				endReached = true;
			}
		}
		return result(false, scrolls, endReached, matches, null);
	}

	// waits until no accessibility event came for SETTLE_MS. Best effort, as a
	// dump's wait: a screen that never stops is looked at anyway
	private static void settle(UiAutomation automation) {
		try {
			automation.waitForIdle(SETTLE_MS, SETTLE_TIMEOUT_MS);
		} catch (TimeoutException e) {
			Log.w(TAG, "screen not still within " + SETTLE_TIMEOUT_MS + "ms; looking anyway");
		}
	}

	// the id of the top window under the point, or -1 when no window has it: a
	// swipe there, such as over the keyboard, moves no list of the dump
	private static int windowAt(Look look, int x, int y) {
		for (Object[] window : look.windows) {
			if (((Rect) window[1]).contains(x, y)) return (int) window[0];
		}
		return -1;
	}

	/**
	 * The swipe of device.io.swipe, and a hold before the lift if asked for.
	 * @param windowId the window under the finger; a scroll elsewhere does not
	 *                 count. With -1 no scroll counts
	 * @return true when a scroll event shows it moved a list
	 */
	@SuppressWarnings("deprecation") // recycle() is a no-op on API 33+, still frees pools below
	private static boolean swipe(UiAutomation automation, int[] line, int windowId, int durationMs, int holdMs)
			throws Exception {
		final JSONArray actions = new JSONArray()
				.put(new JSONObject().put("type", "press").put("x", line[0]).put("y", line[1]).put("duration", 0))
				.put(new JSONObject().put("type", "move").put("x", line[2]).put("y", line[3]).put("duration", durationMs / 1000.0))
				.put(new JSONObject().put("type", "release").put("duration", holdMs / 1000.0));
		final Exception[] failure = {null};
		try {
			AccessibilityEvent scrolled = automation.executeAndWaitForEvent(() -> {
				try {
					Gestures.perform(automation, actions);
				} catch (Exception e) {
					failure[0] = e;
				}
			}, event -> event.getEventType() == AccessibilityEvent.TYPE_VIEW_SCROLLED
					&& windowId >= 0 && event.getWindowId() == windowId, SCROLL_EVENT_TIMEOUT_MS);
			scrolled.recycle();
		} catch (TimeoutException e) {
			if (failure[0] != null) throw failure[0];
			return false;
		}
		if (failure[0] != null) throw failure[0];
		return true;
	}

	/**
	 * The swipe line: through the middle of the area, from one side to the
	 * other over percent of it, so it does not start at an edge. {x1, y1, x2, y2}
	 */
	static int[] swipeLine(Rect area, String direction, double percent) throws RpcException {
		double width = area.width();
		double height = area.height();
		double verticalOffset = height - height * percent;
		double horizontalOffset = width - width * percent;
		int middleX = (int) Math.round(area.left + width / 2);
		int middleY = (int) Math.round(area.top + height / 2);
		int top = (int) Math.round(area.top + verticalOffset / 2);
		int bottom = (int) Math.round(area.top + height - verticalOffset / 2);
		int left = (int) Math.round(area.left + horizontalOffset / 2);
		int right = (int) Math.round(area.left + width - horizontalOffset / 2);

		switch (direction) {
			case "up":
				return new int[]{middleX, bottom, middleX, top};
			case "down":
				return new int[]{middleX, top, middleX, bottom};
			case "left":
				return new int[]{right, middleY, left, middleY};
			case "right":
				return new int[]{left, middleY, right, middleY};
			default:
				throw new RpcException(RpcException.INVALID_PARAMS, "unknown direction '" + direction + "'");
		}
	}

	@SuppressWarnings("deprecation") // recycle() is a no-op on API 33+, still frees pools below
	private static Look look(UiAutomation automation, String strategy, String value, int index) {
		Look look = new Look();
		List<AccessibilityNodeInfo> roots = UiTreeSerializer.collectRoots(automation, false);
		try {
			for (AccessibilityNodeInfo root : roots) {
				Rect bounds = new Rect();
				root.getBoundsInScreen(bounds);
				look.windows.add(new Object[]{root.getWindowId(), bounds});
				visit(root, strategy, value, index, look);
			}
		} finally {
			for (AccessibilityNodeInfo root : roots) root.recycle();
		}
		return look;
	}

	// depth first, the order of a dump, so the first ScrollView and the index of
	// a match are the same as in a dump
	@SuppressWarnings("deprecation")
	private static void visit(AccessibilityNodeInfo node, String strategy, String value, int index, Look look) {
		Rect bounds = new Rect();
		node.getBoundsInScreen(bounds);
		if (isListed(node, bounds)) {
			if (look.scrollArea == null && DEFAULT_SCROLL_CLASS.equals(str(node.getClassName()))) {
				look.scrollArea = bounds;
			}
			if (matches(node, strategy, value)) {
				if (look.matches == index) {
					look.visible = node.isVisibleToUser();
					if (look.visible) look.element = AccessibilityNodeInfo.obtain(node);
				}
				look.matches++;
			}
		}
		for (int i = 0; i < node.getChildCount(); i++) {
			AccessibilityNodeInfo child = UiTreeSerializer.getChild(node, i);
			if (child == null) continue;
			try {
				visit(child, strategy, value, index, look);
			} finally {
				child.recycle();
			}
		}
	}

	// whether dump ui lists the node (isScreenElement of the host): it has a label
	// or can be tapped, and a size. Only what the dump lists counts.
	private static boolean isListed(AccessibilityNodeInfo node, Rect bounds) {
		if (bounds.width() <= 0 || bounds.height() <= 0) return false;
		boolean labeled = !str(node.getText()).isEmpty() || !str(node.getContentDescription()).isEmpty()
				|| !str(node.getHintText()).isEmpty() || node.getViewIdResourceName() != null
				|| !paneTitle(node).isEmpty() || UiTreeSerializer.hasPosition(node.getRangeInfo());
		return labeled || node.isClickable() || node.isCheckable() || "android.webkit.WebView".equals(str(node.getClassName()));
	}

	// getPaneTitle() came with API 28
	private static String paneTitle(AccessibilityNodeInfo node) {
		return Build.VERSION.SDK_INT >= Build.VERSION_CODES.P ? str(node.getPaneTitle()) : "";
	}

	private static boolean matches(AccessibilityNodeInfo node, String strategy, String value) {
		switch (strategy) {
			case STRATEGY_ACCESSIBILITY_ID:
				return value.equals(str(node.getContentDescription()));
			case STRATEGY_ID:
				String id = node.getViewIdResourceName();
				return id != null && (id.equals(value) || id.endsWith(":id/" + value));
			case STRATEGY_CLASS_NAME:
				return value.equals(str(node.getClassName()));
			default:
				return !node.isShowingHintText() && value.equals(str(node.getText()));
		}
	}

	@SuppressWarnings("deprecation") // recycle() is a no-op on API 33+, still frees pools below
	private static JSONObject result(boolean found, int scrolls, boolean endReached, int matches,
			AccessibilityNodeInfo element) throws Exception {
		JSONObject result = new JSONObject()
				.put("found", found)
				.put("scrolls", scrolls)
				.put("endReached", endReached)
				.put("matches", matches);
		if (element != null) {
			Rect bounds = new Rect();
			element.getBoundsInScreen(bounds);
			result.put("element", new JSONObject()
					.put("class", str(element.getClassName()))
					.put("text", element.isShowingHintText() ? "" : str(element.getText()))
					.put("content-desc", str(element.getContentDescription()))
					.put("resource-id", element.getViewIdResourceName() == null ? "" : element.getViewIdResourceName())
					.put("rect", new JSONObject()
							.put("x", bounds.left).put("y", bounds.top)
							.put("width", bounds.width()).put("height", bounds.height())));
			element.recycle();
		}
		return result;
	}

	private static Rect toRect(JSONObject area) throws Exception {
		if (area == null) return null;
		long x = area.getLong("x");
		long y = area.getLong("y");
		long width = area.getLong("width");
		long height = area.getLong("height");
		// every value fits in an int first, so the sums cannot wrap in a long;
		// Rect.width() and height() subtract in int, so the size has to fit too
		if (!fitsInt(x, y, width, height) || !fitsInt(x + width, y + height)) {
			throw new RpcException(RpcException.INVALID_PARAMS, "area is outside the range of a screen");
		}
		return new Rect((int) x, (int) y, (int) (x + width), (int) (y + height));
	}

	private static boolean fitsInt(long... values) {
		for (long value : values) {
			if (value < Integer.MIN_VALUE || value > Integer.MAX_VALUE) return false;
		}
		return true;
	}

	private static String str(CharSequence cs) {
		return cs == null ? "" : cs.toString();
	}
}
