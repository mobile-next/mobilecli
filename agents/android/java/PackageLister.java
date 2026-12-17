package com.mobilenext.mobilecli;

import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInfo;
import android.content.res.AssetManager;
import android.content.res.Configuration;
import android.content.res.Resources;
import android.os.IBinder;
import android.util.DisplayMetrics;

import org.json.JSONArray;
import org.json.JSONObject;

import java.lang.reflect.Method;
import java.util.List;

/**
 * Lists installed packages through IPackageManager, no Context needed.
 * Served by DeviceServer as a JSON array of {packageName, appName, version, versionCode}.
 */
public class PackageLister {

	@SuppressWarnings("unchecked")
	static JSONArray listPackages() throws Exception {
		Object parceledList = getInstalledPackages(packageManager());
		List<PackageInfo> packages = (List<PackageInfo>) parceledList.getClass().getMethod("getList").invoke(parceledList);

		JSONArray result = new JSONArray();
		for (PackageInfo pkg : packages) {
			JSONObject entry = new JSONObject();
			entry.put("packageName", pkg.packageName);
			entry.put("appName", displayName(pkg));
			entry.put("version", pkg.versionName == null ? "" : pkg.versionName);
			entry.put("versionCode", versionCode(pkg));
			result.put(entry);
		}
		return result;
	}

	/**
	 * What the host needs to know to tell whether the app can be a debug build of
	 * Flutter: {packageName, debuggable, installedAt}. installedAt, in ms since the
	 * epoch, changes with every install of the app.
	 */
	static JSONObject describe(String packageName) throws Exception {
		JSONObject result = new JSONObject().put("packageName", packageName);
		PackageInfo pkg = packageName.isEmpty() ? null : getPackageInfo(packageManager(), packageName);
		if (pkg == null || pkg.applicationInfo == null) {
			return result;
		}
		boolean debuggable = (pkg.applicationInfo.flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0;
		return result.put("debuggable", debuggable).put("installedAt", pkg.lastUpdateTime);
	}

	// IPackageManager via ServiceManager (hidden API); app_process runs as shell, no Context available
	private static Object packageManager() throws Exception {
		Class<?> serviceManager = Class.forName("android.os.ServiceManager");
		IBinder binder = (IBinder) serviceManager.getMethod("getService", String.class).invoke(null, "package");
		Class<?> ipmStub = Class.forName("android.content.pm.IPackageManager$Stub");
		return ipmStub.getMethod("asInterface", IBinder.class).invoke(null, binder);
	}

	// flags became long in Android 13 (API 33); earlier releases take int
	private static PackageInfo getPackageInfo(Object ipm, String packageName) throws Exception {
		final int userId = 0;
		try {
			Method m = ipm.getClass().getMethod("getPackageInfo", String.class, long.class, int.class);
			return (PackageInfo) m.invoke(ipm, packageName, 0L, userId);
		} catch (NoSuchMethodException e) {
			Method m = ipm.getClass().getMethod("getPackageInfo", String.class, int.class, int.class);
			return (PackageInfo) m.invoke(ipm, packageName, 0, userId);
		}
	}

	// flags became long in Android 13 (API 33); earlier releases take int
	private static Object getInstalledPackages(Object ipm) throws Exception {
		final int userId = 0;
		try {
			Method m = ipm.getClass().getMethod("getInstalledPackages", long.class, int.class);
			return m.invoke(ipm, 0L, userId);
		} catch (NoSuchMethodException e) {
			Method m = ipm.getClass().getMethod("getInstalledPackages", int.class, int.class);
			return m.invoke(ipm, 0, userId);
		}
	}

	// getLongVersionCode is API 28+; fall back to the int field on 26/27
	@SuppressWarnings("deprecation")
	private static long versionCode(PackageInfo pkg) {
		try {
			return pkg.getLongVersionCode();
		} catch (NoSuchMethodError e) {
			return pkg.versionCode;
		}
	}

	@SuppressWarnings("deprecation") // no Context here, so the raw Resources constructor is the only option
	private static String displayName(PackageInfo pkg) {
		ApplicationInfo appInfo = pkg.applicationInfo;
		if (appInfo == null) {
			return pkg.packageName;
		}
		if (appInfo.nonLocalizedLabel != null) {
			return appInfo.nonLocalizedLabel.toString();
		}
		if (appInfo.labelRes != 0 && appInfo.sourceDir != null) {
			try {
				AssetManager assets = AssetManager.class.getDeclaredConstructor().newInstance();
				AssetManager.class.getMethod("addAssetPath", String.class).invoke(assets, appInfo.sourceDir);
				Resources res = new Resources(assets, new DisplayMetrics(), new Configuration());
				String label = res.getString(appInfo.labelRes);
				if (!label.isEmpty()) {
					return label;
				}
			} catch (Exception ignored) {
			}
		}
		return pkg.packageName;
	}
}
