package android.util;

import java.util.Arrays;

/** The part of android.util.Base64 the network agent uses, for running it on a desktop JVM. */
public final class Base64 {
	public static final int DEFAULT = 0;
	public static final int NO_WRAP = 2;

	private Base64() { }

	public static byte[] decode(String text, int flags) {
		return java.util.Base64.getMimeDecoder().decode(text);
	}

	public static String encodeToString(byte[] bytes, int flags) {
		return encodeToString(bytes, 0, bytes.length, flags);
	}

	public static String encodeToString(byte[] bytes, int offset, int length, int flags) {
		return java.util.Base64.getEncoder().encodeToString(Arrays.copyOfRange(bytes, offset, offset + length));
	}
}
