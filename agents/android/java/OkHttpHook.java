package com.mobilenext.mobilecli;

import android.util.Base64;
import android.util.Log;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.util.Arrays;
import java.util.HashMap;
import java.util.Iterator;
import java.util.Locale;
import java.util.Map;

/** Reflective OkHttp interceptor so the injected dex has no OkHttp dependency. */
final class OkHttpHook {
	private static final String TAG = "OkHttpHook";
	private static volatile Object installedInterceptor;

	private OkHttpHook() { }

	static synchronized void install() {
		if (installedInterceptor != null) {
			return;
		}
		try {
			Object app = Class.forName("android.app.ActivityThread")
				.getMethod("currentApplication").invoke(null);
			if (app == null) {
				throw new IllegalStateException("application unavailable");
			}
			ClassLoader loader = (ClassLoader) app.getClass().getMethod("getClassLoader").invoke(app);
			Class<?> clientClass = Class.forName("okhttp3.OkHttpClient", false, loader);
			Class<?> interceptorClass = Class.forName("okhttp3.Interceptor", false, loader);
			Object interceptor = Proxy.newProxyInstance(loader, new Class<?>[]{interceptorClass},
				new Handler());
			if (!nativeInstall(clientClass, interceptor)) {
				throw new IllegalStateException("JVMTI getter breakpoint unavailable");
			}
			installedInterceptor = interceptor;
			Log.i(TAG, "OkHttp interceptor installed");
		} catch (ClassNotFoundException e) {
			Log.i(TAG, "OkHttp is not present in the app");
		} catch (Exception | LinkageError e) {
			Log.e(TAG, "Failed to install OkHttp interceptor", e);
		}
	}

	// The attached JVMTI library registers this native method before start().
	private static native boolean nativeInstall(Class<?> clientClass, Object interceptor);

	private static final class Handler implements InvocationHandler {
		@Override public Object invoke(Object proxy, Method method, Object[] args) throws Throwable {
			if (!"intercept".equals(method.getName())) {
				if ("hashCode".equals(method.getName())) {
					return System.identityHashCode(proxy);
				}
				if ("equals".equals(method.getName())) {
					return proxy == args[0];
				}
				return "mobilecli network interceptor";
			}
			return intercept(args[0]);
		}
	}

	static Object intercept(Object chain) throws Throwable {
		Object request = call(chain, "request");
		String url = call(request, "url").toString();
		String method = (String) call(request, "method");
		// Read the body only for requests that will actually pause. Reading it for
		// every request wastes a copy and, for a streaming body that does not
		// declare isOneShot/isDuplex, the later writeTo from proceed would send a
		// truncated upload — corrupting the app's own request just because we attached.
		if (!Network.shouldPause(method, url)) {
			return call(chain, "proceed", request);
		}
		JSONObject headers = headersToJson(call(request, "headers"));
		byte[] body = requestBodyBytes(request);
		if (body != null) {
			// Capturing consumed the body with writeTo; a stream-backed body that does
			// not declare isOneShot would then send nothing. Send the captured bytes.
			request = withBody(request, body);
		}
		Network.Pause pause = Network.pause(method, url, headers, body, isRepeatable(request));
		if (pause == null) {
			return call(chain, "proceed", request);
		}
		Network.Verdict verdict = Network.await(pause);
		while (verdict instanceof Network.Fetch) {
			fetch(chain, request, (Network.Fetch) verdict);
			verdict = Network.await(pause);
		}
		switch (verdict.action) {
			case "fulfill":
				return failOpenToIO(request, verdict, true);
			case "abort":
				throw new IOException("mobilecli network abort: "
					+ verdict.params.optString("errorCode", "failed"));
			case "continue":
				if (verdict.params.has("url") || verdict.params.has("method")
					|| verdict.params.has("headers") || verdict.params.has("body")) {
					request = failOpenToIO(request, verdict, false);
				}
				return call(chain, "proceed", request);
			case "lost":
				throw new IOException("mobilecli network: " + Network.ENDED);
			case "cancelled":
				throw new IOException("Canceled");
			default:
				throw new IOException("unknown network decision: " + verdict.action);
		}
	}

	/**
	 * Sends the request on the thread of the app, so that its cookies, authentication and
	 * certificate pinning apply, and reports the response or the error.
	 */
	private static void fetch(Object chain, Object request, Network.Fetch fetch) throws Throwable {
		Object okHttpCall = okHttpCall(chain);
		if (okHttpCall == null) {
			Network.failFetch(fetch, "fetch needs OkHttp 3.9 or later", false);
			return;
		}
		Thread watcher = new Thread(() -> Network.watch(fetch, () -> cancel(okHttpCall)), "mobilecli-fetch");
		watcher.setDaemon(true);
		watcher.start();
		try {
			Object response = call(chain, "proceed", overrideRequest(request, fetch.params));
			byte[] body;
			try {
				body = readBody(fetch, (InputStream) call(call(response, "body"), "byteStream"));
			} finally {
				// OkHttp refuses the next proceed while a response is open
				call(response, "close");
			}
			Network.Event event = Network.responseEvent(fetch, new JSONObject()
				.put("url", call(call(response, "request"), "url").toString())
				.put("status", call(response, "code"))
				.put("statusText", call(response, "message"))
				.put("headers", responseHeadersToJson(call(response, "headers"))), body);
			if (isTrue(okHttpCall, "isCanceled")) {
				throw new IOException("Canceled");
			}
			Network.finishFetch(fetch, event);
		} catch (Throwable e) {
			// everything ends up in the event, also what OkHttp throws for a bad override
			if (isTrue(okHttpCall, "isCanceled")) {
				Network.failFetch(fetch, "the app cancelled the request or stopped waiting for it", true);
			} else {
				Network.failFetch(fetch, e.getMessage() == null ? e.toString() : e.getMessage(), false);
			}
		}
	}

	/** The call a chain belongs to, or null before OkHttp 3.9, where nothing could end a fetch. */
	private static Object okHttpCall(Object chain) throws Throwable {
		try {
			return call(chain, "call");
		} catch (NoSuchMethodException e) {
			return null;
		}
	}

	private static void cancel(Object okHttpCall) {
		try {
			call(okHttpCall, "cancel");
		} catch (Throwable e) {
			Log.w(TAG, "could not cancel a fetch", e);
		}
	}

	private static byte[] readBody(Network.Fetch fetch, InputStream stream) throws IOException {
		ByteArrayOutputStream body = new ByteArrayOutputStream();
		byte[] buffer = new byte[64 * 1024];
		int count;
		while ((count = stream.read(buffer)) != -1) {
			Network.hold(fetch, count);
			body.write(buffer, 0, count);
		}
		return body.toByteArray();
	}

	// A malformed host verdict (bad url/method/headers, GET with a body) makes the
	// OkHttp builders throw IllegalArgumentException/JSONException. Those are not
	// IOExceptions, so on an async call OkHttp lets them escape on the dispatcher
	// thread and crash the app. Wrap them so the request fails cleanly instead.
	private static Object failOpenToIO(Object request, Network.Verdict verdict, boolean fulfill) throws IOException {
		try {
			return fulfill ? syntheticResponse(request, verdict.params)
				: overrideRequest(request, verdict.params);
		} catch (IOException e) {
			throw e;
		} catch (Throwable e) {
			throw new IOException("mobilecli network " + (fulfill ? "fulfill" : "continue")
				+ " failed: " + e.getMessage(), e);
		}
	}

	private static JSONObject headersToJson(Object headers) throws Throwable {
		JSONObject result = new JSONObject();
		int size = ((Number) call(headers, "size")).intValue();
		for (int i = 0; i < size; i++) {
			String name = (String) call(headers, "name", i);
			String value = (String) call(headers, "value", i);
			result.put(name, value);
		}
		return result;
	}

	/**
	 * Like headersToJson, but keeps every value of a repeated header. Cookies are separated by
	 * a line break, because a comma can be part of one.
	 */
	private static JSONObject responseHeadersToJson(Object headers) throws Throwable {
		JSONObject result = new JSONObject();
		Map<String, String> names = new HashMap<>();
		int size = ((Number) call(headers, "size")).intValue();
		for (int i = 0; i < size; i++) {
			String name = (String) call(headers, "name", i);
			String value = (String) call(headers, "value", i);
			String first = names.get(name.toLowerCase(Locale.ROOT));
			if (first == null) {
				names.put(name.toLowerCase(Locale.ROOT), name);
				result.put(name, value);
			} else {
				String separator = isSetCookie(name) ? "\n" : ", ";
				result.put(first, result.getString(first) + separator + value);
			}
		}
		return result;
	}

	private static boolean isSetCookie(String name) {
		return "set-cookie".equalsIgnoreCase(name);
	}

	/** False when the body can be written only once, or when there is no telling. */
	private static boolean isRepeatable(Object request) {
		try {
			Object body = call(request, "body");
			return body == null
				|| !(isTrue(body, "isOneShot") || isTrue(body, "isDuplex") || isUnrepeatableBeforeOkHttp314(request, body));
		} catch (Throwable e) {
			return false;
		}
	}

	/** OkHttp 3.14 replaced this marker with isOneShot. */
	private static boolean isUnrepeatableBeforeOkHttp314(Object request, Object body) {
		try {
			return Class.forName("okhttp3.internal.http.UnrepeatableRequestBody", false,
				request.getClass().getClassLoader()).isInstance(body);
		} catch (ClassNotFoundException e) {
			return false;
		}
	}

	/** False too when this OkHttp version does not have the method. */
	private static boolean isTrue(Object target, String name) throws Throwable {
		try {
			return Boolean.TRUE.equals(call(target, name));
		} catch (NoSuchMethodException e) {
			return false;
		}
	}

	private static byte[] requestBodyBytes(Object request) {
		try {
			Object body = call(request, "body");
			if (body == null) {
				return null;
			}
			long length = ((Number) call(body, "contentLength")).longValue();
			if (length < 0 || length > 256 * 1024) {
				return null;
			}
			if (isTrue(body, "isOneShot") || isTrue(body, "isDuplex")) {
				return null;
			}
			ClassLoader loader = body.getClass().getClassLoader();
			Class<?> bufferClass = Class.forName("okio.Buffer", true, loader);
			Object buffer = bufferClass.getConstructor().newInstance();
			call(body, "writeTo", buffer);
			return (byte[]) call(buffer, "readByteArray");
		} catch (Throwable e) {
			// Reading a body is observational. A custom RequestBody may reject a
			// second write; leave it intact and report an unavailable body.
			return null;
		}
	}

	private static Object withBody(Object request, byte[] bytes) {
		try {
			Object original = call(request, "body");
			Object body = responseBody(request, bytes, true, call(original, "contentType"));
			Object builder = call(request, "newBuilder");
			call(builder, "method", call(request, "method"), body);
			return call(builder, "build");
		} catch (Throwable e) {
			Log.w(TAG, "could not replace captured request body", e);
			return request;
		}
	}

	private static Object overrideRequest(Object request, JSONObject params) throws Throwable {
		Object builder = call(request, "newBuilder");
		if (params.has("url")) {
			call(builder, "url", params.getString("url"));
		}
		if (params.has("headers")) {
			// Request.Builder.header replaces a same-named header (case-insensitive)
			// and keeps the rest, so an override never drops e.g. Authorization.
			JSONObject headers = params.getJSONObject("headers");
			Iterator<String> names = headers.keys();
			while (names.hasNext()) {
				String name = names.next();
				call(builder, "header", name, headers.getString(name));
			}
		}
		String method = params.optString("method", (String) call(request, "method"));
		Object body = overrideBody(request, params, method);
		if (body != call(request, "body") || params.has("method")) {
			call(builder, "method", method, body);
		}
		if (body == null) {
			// the server would wait for a body that these announce
			call(builder, "removeHeader", "Content-Length");
			call(builder, "removeHeader", "Transfer-Encoding");
		}
		return call(builder, "build");
	}

	private static Object overrideBody(Object request, JSONObject params, String method) throws Throwable {
		Object body = call(request, "body");
		byte[] bytes = params.has("body") ? Base64.decode(params.getString("body"), Base64.DEFAULT) : null;
		if (Network.becomesBodyless(params)) {
			return null;
		}
		// and it refuses these without one
		if (body == null && bytes == null && params.has("method")
			&& Arrays.asList("POST", "PUT", "PATCH", "PROPPATCH", "REPORT").contains(method)) {
			bytes = new byte[0];
		}
		boolean isNewType = body != null && hasContentType(params.optJSONObject("headers"));
		if (bytes == null && !isNewType) {
			return body;
		}
		if (bytes == null) {
			bytes = requestBodyBytes(request);
			if (bytes == null) {
				throw new IOException("the content-type of a body that is over 256 KiB, or can only be sent once, cannot be changed without a new body");
			}
		}
		// OkHttp's bridge interceptor replaces the Content-Type header by the media type of the
		// body. So keep the one of the original body, unless there is a new header.
		return responseBody(request, bytes, true, body == null || isNewType ? null : call(body, "contentType"));
	}

	private static boolean hasContentType(JSONObject headers) {
		if (headers != null) {
			for (Iterator<String> names = headers.keys(); names.hasNext();) {
				if ("content-type".equalsIgnoreCase(names.next())) {
					return true;
				}
			}
		}
		return false;
	}

	private static Object syntheticResponse(Object request, JSONObject params) throws Throwable {
		ClassLoader loader = request.getClass().getClassLoader();
		Object builder = Class.forName("okhttp3.Response$Builder", true, loader)
			.getConstructor().newInstance();
		call(builder, "request", request);
		Class<?> protocolClass = Class.forName("okhttp3.Protocol", true, loader);
		@SuppressWarnings({"unchecked", "rawtypes"})
		Object http11 = Enum.valueOf((Class<? extends Enum>) protocolClass.asSubclass(Enum.class), "HTTP_1_1");
		call(builder, "protocol", http11);
		int status = params.getInt("status");
		call(builder, "code", status);
		call(builder, "message", "mobilecli synthetic response");
		JSONObject headers = params.optJSONObject("headers");
		if (headers != null) {
			Iterator<String> names = headers.keys();
			while (names.hasNext()) {
				String name = names.next();
				String value = headers.getString(name);
				// OkHttp allows no line break in a header, and a cookie is one header each
				for (String single : isSetCookie(name) ? value.split("\n") : new String[]{value}) {
					call(builder, "addHeader", name, single);
				}
			}
		}
		byte[] bytes = params.has("body") ? Base64.decode(params.getString("body"), Base64.DEFAULT) : new byte[0];
		call(builder, "body", responseBody(request, bytes, false, null));
		return call(builder, "build");
	}

	private static Object responseBody(Object request, byte[] bytes, boolean requestBody, Object mediaType) throws Throwable {
		ClassLoader loader = request.getClass().getClassLoader();
		Class<?> bodyClass = Class.forName(requestBody ? "okhttp3.RequestBody" : "okhttp3.ResponseBody", true, loader);
		for (Method method : bodyClass.getMethods()) {
			if (!method.getName().equals("create") || !java.lang.reflect.Modifier.isStatic(method.getModifiers())) {
				continue;
			}
			Class<?>[] types = method.getParameterTypes();
			if (types.length != 2) {
				continue;
			}
			if (types[0] == byte[].class && types[1].getName().equals("okhttp3.MediaType")) {
				return invoke(method, null, bytes, mediaType);
			}
			if (types[1] == byte[].class && types[0].getName().equals("okhttp3.MediaType")) {
				return invoke(method, null, mediaType, bytes);
			}
		}
		throw new IOException("unsupported OkHttp body factory");
	}

	private static Object call(Object target, String name, Object... args) throws Throwable {
		for (Method method : target.getClass().getMethods()) {
			if (!method.getName().equals(name) || method.getParameterTypes().length != args.length) {
				continue;
			}
			Class<?>[] types = method.getParameterTypes();
			boolean fits = true;
			for (int i = 0; i < args.length; i++) {
				if (args[i] != null && !boxed(types[i]).isInstance(args[i])) {
					fits = false;
					break;
				}
			}
			if (fits) {
				// the class can be private to OkHttp even though the method is public
				method.setAccessible(true);
				return invoke(method, target, args);
			}
		}
		throw new NoSuchMethodException(target.getClass().getName() + "." + name);
	}

	private static Class<?> boxed(Class<?> type) {
		if (type == int.class) {
			return Integer.class;
		}
		if (type == long.class) {
			return Long.class;
		}
		if (type == boolean.class) {
			return Boolean.class;
		}
		return type;
	}

	private static Object invoke(Method method, Object target, Object... args) throws Throwable {
		try {
			return method.invoke(target, args);
		} catch (InvocationTargetException e) {
			throw e.getCause();
		}
	}
}
