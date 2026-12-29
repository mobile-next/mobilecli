package android.util;

/** The part of android.util.Log the network agent uses, for running it on a desktop JVM. */
public final class Log {
	private Log() { }

	public static int i(String tag, String message) {
		return 0;
	}

	public static int w(String tag, String message) {
		return w(tag, message, null);
	}

	public static int w(String tag, String message, Throwable error) {
		System.err.println(tag + ": " + message + ": " + error);
		return 0;
	}

	public static int e(String tag, String message, Throwable error) {
		return w(tag, message, error);
	}
}
