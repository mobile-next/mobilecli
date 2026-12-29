package com.mobilenext.mobilecli;

import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/**
 * Checks which windows a normal dump leaves out, on a desktop JVM.
 * Run it with "make test-overlays".
 */
public final class OverlayWindowsTest {

	private static final String SYSTEM_UI = "com.android.systemui";
	private static final String GESTURES = "com.samsung.android.sidegesturepad";
	private static final String LAUNCHER = "com.sec.android.app.launcher";

	// ids and sizes of the Samsung windows are from a Galaxy S25 Ultra (1080x2340)
	private static final FakeWindow APP = new FakeWindow("com.android.settings", 1080, 2340, "recycler_view");
	private static final FakeWindow STATUS_BAR = new FakeWindow(SYSTEM_UI, 1080, 96, "status_bar", "clock");
	private static final FakeWindow NAVIGATION_BAR = new FakeWindow(SYSTEM_UI, 1080, 126, "navigation_bar_view");
	private static final FakeWindow SHADE = new FakeWindow(SYSTEM_UI, 1080, 2340, "notification_panel");
	private static final FakeWindow VOLUME_PANEL =
			new FakeWindow(SYSTEM_UI, 200, 900, "volume_dialog", "volume_row_slider");
	private static final FakeWindow GESTURE_HANDLE =
			new FakeWindow(GESTURES, 47, 2148, "visible_handler", "visible_area");
	private static final FakeWindow EDGE_TRIGGER =
			new FakeWindow(LAUNCHER, 80, 266, "trigger_container", "trigger_view");
	private static final FakeWindow HOME = new FakeWindow(LAUNCHER, 1080, 2340, "workspace");

	private OverlayWindowsTest() { }

	private static final class FakeWindow implements OverlayWindows.Window {
		private final String packageName;
		private final long area;
		private final Set<String> ids = new HashSet<>();

		FakeWindow(String packageName, int width, int height, String... names) {
			this.packageName = packageName;
			this.area = (long) width * height;
			for (String name : names) {
				ids.add(name.contains(":id/") ? name : packageName + ":id/" + name);
			}
		}

		@Override
		public String packageName() {
			return packageName;
		}

		@Override
		public long area() {
			return area;
		}

		@Override
		public boolean contains(String resourceId) {
			return ids.contains(resourceId);
		}

		@Override
		public String toString() {
			return packageName + ids;
		}
	}

	private static void testVolumePanelStaysBesideAnAppAndTheBarsGo() {
		equal(Arrays.asList(VOLUME_PANEL, APP), dump(VOLUME_PANEL, STATUS_BAR, APP, NAVIGATION_BAR));
	}

	private static void testVolumePanelOfOtherVersionsStays() {
		// the last one is drawn by a plugin, which brings the ids of its own package
		for (String id : new String[] {"volume_dialog_root", "volume_panel_view", "volume_panel_expand_view",
				"com.samsung.android.soundassistant:id/volume_seekbar"}) {
			FakeWindow panel = new FakeWindow(SYSTEM_UI, 199, 661, id);
			equal(Arrays.asList(panel, APP), dump(panel, STATUS_BAR, APP));
		}
	}

	private static void testSystemUiStaysWhenItIsTheScreen() {
		equal(Arrays.asList(SHADE, STATUS_BAR, APP),
				OverlayWindows.withoutOverlays(Arrays.asList(SHADE, STATUS_BAR, APP), true));
		equal(Arrays.asList(STATUS_BAR, SHADE), dump(STATUS_BAR, SHADE));
	}

	private static void testSamsungHandlesGo() {
		equal(Collections.singletonList(APP),
				dump(GESTURE_HANDLE, GESTURE_HANDLE, EDGE_TRIGGER, STATUS_BAR, APP));
	}

	private static void testSamsungHandlesAreNotAnAppBesideSystemUi() {
		equal(Arrays.asList(STATUS_BAR, SHADE), dump(GESTURE_HANDLE, EDGE_TRIGGER, STATUS_BAR, SHADE));
	}

	private static void testScreensOfTheSamePackagesStay() {
		FakeWindow gestureSettings = new FakeWindow(GESTURES, 1080, 2340, "settings_container");
		equal(Collections.singletonList(HOME), dump(EDGE_TRIGGER, STATUS_BAR, HOME));
		equal(Collections.singletonList(gestureSettings), dump(GESTURE_HANDLE, gestureSettings));
	}

	private static void testLargeWindowWithTheTriggerStays() {
		FakeWindow openPanel = new FakeWindow(LAUNCHER, 400, 2340, "trigger_container");
		equal(Arrays.asList(openPanel, APP), dump(openPanel, APP));
	}

	private static void testUnknownWindowsStay() {
		FakeWindow permission = new FakeWindow("com.google.android.permissioncontroller", 960, 500, "grant_dialog");
		FakeWindow noPackage = new FakeWindow("", 10, 10);
		equal(Arrays.asList(permission, noPackage, APP), dump(permission, noPackage, APP));
	}

	private static void testOnlyHandlesAreBetterThanNothing() {
		equal(Collections.singletonList(GESTURE_HANDLE), dump(GESTURE_HANDLE));
		equal(Collections.emptyList(), dump());
	}

	private static List<FakeWindow> dump(FakeWindow... windows) {
		return OverlayWindows.withoutOverlays(Arrays.asList(windows), false);
	}

	private static void equal(Object expected, Object actual) {
		if (!expected.equals(actual)) {
			throw new AssertionError("expected " + expected + ", got " + actual);
		}
	}

	public static void main(String[] args) {
		testVolumePanelStaysBesideAnAppAndTheBarsGo();
		testVolumePanelOfOtherVersionsStays();
		testSystemUiStaysWhenItIsTheScreen();
		testSamsungHandlesGo();
		testSamsungHandlesAreNotAnAppBesideSystemUi();
		testScreensOfTheSamePackagesStay();
		testLargeWindowWithTheTriggerStays();
		testUnknownWindowsStay();
		testOnlyHandlesAreBetterThanNothing();
		System.out.println("all tests passed");
	}
}
