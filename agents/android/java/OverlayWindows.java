package com.mobilenext.mobilecli;

import java.util.ArrayList;
import java.util.List;

/**
 * Decides which windows a normal dump leaves out because they only decorate the
 * screen. Has no Android types, so "make test-overlays" runs it on a desktop JVM.
 */
final class OverlayWindows {

	static final String SYSTEM_UI_PACKAGE = "com.android.systemui";

	// The volume panel doesn't take the focus, so it can't be recognised as the
	// active window. Its ids depend on who draws it inside System UI.
	private static final String[] VOLUME_PANEL_IDS = {
		// AOSP: Android 8 to 16, and the main branch after that
		SYSTEM_UI_PACKAGE + ":id/volume_dialog",
		SYSTEM_UI_PACKAGE + ":id/volume_dialog_root",
		// Samsung One UI: the panel, and the same panel expanded
		SYSTEM_UI_PACKAGE + ":id/volume_panel_view",
		SYSTEM_UI_PACKAGE + ":id/volume_panel_expand_view",
		// Samsung Sound Assistant replaces the panel. The window still belongs to
		// System UI, but its ids carry the package of the plugin.
		"com.samsung.android.soundassistant:id/volume_seekbar",
	};

	// Samsung One Hand Operation +: a full-height gesture handle on each side.
	// The settings screen of the same app has none of these ids.
	private static final String GESTURE_HANDLE_PACKAGE = "com.samsung.android.sidegesturepad";
	private static final String[] GESTURE_HANDLE_IDS = {
		GESTURE_HANDLE_PACKAGE + ":id/visible_handler",
		GESTURE_HANDLE_PACKAGE + ":id/visible_area",
	};

	// Samsung edge panel: a sliver on the edge of the screen that opens it. It
	// belongs to the launcher, like the home screen, so its size is checked too.
	private static final String EDGE_TRIGGER_PACKAGE = "com.sec.android.app.launcher";
	private static final String[] EDGE_TRIGGER_IDS = {
		EDGE_TRIGGER_PACKAGE + ":id/trigger_container",
		EDGE_TRIGGER_PACKAGE + ":id/trigger_view",
		EDGE_TRIGGER_PACKAGE + ":id/default_trigger",
	};
	private static final int EDGE_TRIGGER_MAX_SCREEN_PERCENT = 5;

	/** What the decision needs to know about a window. */
	interface Window {
		String packageName();

		long area();

		/** Whether any node of the window has this full resource id. */
		boolean contains(String resourceId);
	}

	private OverlayWindows() { }

	/**
	 * The windows worth dumping, in the same order. System UI is only noise next to
	 * an app: on the lock screen, the notification shade, or mid launch before the
	 * app has a window, it is the screen itself and stays.
	 */
	static <T extends Window> List<T> withoutOverlays(List<T> windows, boolean systemUiIsActive) {
		long screenArea = 0;
		for (T window : windows) {
			screenArea = Math.max(screenArea, window.area());
		}

		// The handles go first, so that they don't count as an app beside System UI.
		List<T> withoutHandles = new ArrayList<>();
		boolean hasApp = false;
		for (T window : windows) {
			if (isEdgeHandle(window, screenArea)) {
				continue;
			}
			withoutHandles.add(window);
			hasApp |= !isSystemUi(window);
		}
		if (withoutHandles.isEmpty()) {
			return windows;
		}
		if (systemUiIsActive || !hasApp) {
			return withoutHandles;
		}

		List<T> kept = new ArrayList<>();
		for (T window : withoutHandles) {
			if (!isSystemUi(window) || containsAny(window, VOLUME_PANEL_IDS)) {
				kept.add(window);
			}
		}
		return kept;
	}

	// Status bar, navigation bar, notification shade and volume panel all belong to System UI.
	private static boolean isSystemUi(Window window) {
		return SYSTEM_UI_PACKAGE.equals(window.packageName());
	}

	private static boolean isEdgeHandle(Window window, long screenArea) {
		if (GESTURE_HANDLE_PACKAGE.equals(window.packageName())) {
			return containsAny(window, GESTURE_HANDLE_IDS);
		}
		return EDGE_TRIGGER_PACKAGE.equals(window.packageName())
				&& window.area() * 100 <= screenArea * EDGE_TRIGGER_MAX_SCREEN_PERCENT
				&& containsAny(window, EDGE_TRIGGER_IDS);
	}

	private static boolean containsAny(Window window, String[] resourceIds) {
		for (String resourceId : resourceIds) {
			if (window.contains(resourceId)) {
				return true;
			}
		}
		return false;
	}
}
