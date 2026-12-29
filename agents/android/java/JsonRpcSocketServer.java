package com.mobilenext.mobilecli;

import android.net.LocalServerSocket;
import android.net.LocalSocket;
import android.util.Log;

import org.json.JSONObject;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;

/**
 * Serves JSON-RPC 2.0 over a localabstract socket, one request per connection
 * framed as HTTP/1.1 (Content-Length + body). The host reaches it with
 * `adb forward tcp:N localabstract:<name>` and a plain POST.
 *
 * Shared by the standalone app_process tools that need a control channel
 * (UiDumpServer, AvcServer); only the dispatched methods differ.
 */
class JsonRpcSocketServer {

	interface Dispatcher {
		Object dispatch(String method, JSONObject params) throws Exception;
	}

	private static final String TAG = "JsonRpcSocketServer";

	/** A non-empty string param, or INVALID_PARAMS. */
	static String requireParam(JSONObject params, String key) throws RpcException {
		if (params == null) {
			throw new RpcException(RpcException.INVALID_PARAMS, "missing params");
		}
		String v = params.optString(key, null);
		if (v == null || v.isEmpty()) {
			throw new RpcException(RpcException.INVALID_PARAMS, "missing params." + key);
		}
		return v;
	}
	/** Like requireParam, but "" is a valid value; only a missing or non-string one is rejected. */
	static String requireStringParam(JSONObject params, String key) throws RpcException {
		Object v = params == null ? null : params.opt(key);
		if (!(v instanceof String)) {
			throw new RpcException(RpcException.INVALID_PARAMS, "params." + key + " must be a string");
		}
		return (String) v;
	}

	private static final String JSONRPC_VERSION = "2.0";
	private static final String CONTENT_LENGTH_PREFIX = "content-length:";

	// A larger body is rejected before allocation, and a stalled peer can't pin
	// the accept thread past the read timeout.
	private static final int MAX_CONTENT_LENGTH = 6 << 20; // 6 MiB, the daemon knows it as maxNetworkAnswerBytes
	private static final int READ_TIMEOUT_MS = 5_000;

	private final String socketName;
	private final Dispatcher dispatcher;
	private final boolean concurrent;
	private volatile boolean running = true;
	private LocalServerSocket serverSocket;
	// set by a dispatched method that must act only once its reply has gone out
	private Runnable afterReply;

	JsonRpcSocketServer(String socketName, Dispatcher dispatcher) {
		this(socketName, dispatcher, false);
	}

	JsonRpcSocketServer(String socketName, Dispatcher dispatcher, boolean concurrent) {
		this.socketName = socketName;
		this.dispatcher = dispatcher;
		this.concurrent = concurrent;
	}

	/** Binds and serves on the calling thread until stop() or a socket error. */
	void start() throws Exception {
		bind();
		serve();
	}

	/**
	 * Binds now, so a caller that must own the name fails when another process
	 * already holds it, then serves on a daemon thread.
	 */
	void bindAndServeDaemon() throws IOException {
		bind();
		Thread thread = new Thread(() -> {
			try {
				serve();
			} catch (Exception e) {
				Log.w(TAG, "server on " + socketName + " stopped: " + e.getMessage());
			}
		}, "jsonrpc-" + socketName);
		thread.setDaemon(true);
		thread.start();
	}

	private void bind() throws IOException {
		serverSocket = new LocalServerSocket(socketName);
		Log.i(TAG, "Listening on localabstract:" + socketName);
	}

	private void serve() throws Exception {
		while (running) {
			LocalSocket conn;
			try {
				conn = serverSocket.accept();
			} catch (Exception e) {
				if (running) Log.e(TAG, "accept failed on " + socketName, e);
				break;
			}
			if (concurrent) {
				Thread worker = new Thread(() -> serveConnection(conn), "jsonrpc-client-" + socketName);
				worker.setDaemon(true);
				worker.start();
			} else {
				serveConnection(conn);
			}
			runAfterReply();
		}
	}

	/**
	 * Runs action once the reply to the request being dispatched has been written
	 * and its connection closed. Only call it from inside the dispatcher.
	 */
	void afterReply(Runnable action) {
		afterReply = action;
	}

	private void runAfterReply() {
		Runnable action = afterReply;
		afterReply = null;
		if (action != null) {
			action.run();
		}
	}

	private void serveConnection(LocalSocket conn) {
		try {
			handleConnection(conn);
		} catch (Exception | OutOfMemoryError e) {
			// a message can take several times its size, and must not take the app down with it
			Log.e(TAG, "Error handling connection", e);
		} finally {
			try { conn.close(); } catch (Exception ignored) { }
		}
	}

	/** Runs start() on a daemon thread; a bind failure surfaces as a log line there. */
	void startDaemon() {
		Thread thread = new Thread(() -> {
			try {
				start();
			} catch (Exception e) {
				Log.w(TAG, "server on " + socketName + " stopped: " + e.getMessage());
			}
		}, "jsonrpc-" + socketName);
		thread.setDaemon(true);
		thread.start();
	}

	void stop() {
		running = false;
		try {
			if (serverSocket != null) serverSocket.close();
		} catch (Exception ignored) {
		}
	}

	private void handleConnection(LocalSocket conn) throws Exception {
		conn.setSoTimeout(READ_TIMEOUT_MS);
		InputStream in = new BufferedInputStream(conn.getInputStream());

		if (readLine(in) == null) return; // request line

		int contentLength = 0;
		String line;
		while ((line = readLine(in)) != null && !line.isEmpty()) {
			if (line.toLowerCase().startsWith(CONTENT_LENGTH_PREFIX)) {
				try {
					contentLength = Integer.parseInt(line.substring(CONTENT_LENGTH_PREFIX.length()).trim());
				} catch (NumberFormatException e) {
					contentLength = 0;
				}
			}
		}

		if (contentLength < 0 || contentLength > MAX_CONTENT_LENGTH) {
			writeResponse(conn, error(null, RpcException.INVALID_REQUEST, "Content-Length out of bounds"));
			return;
		}

		byte[] body = new byte[contentLength];
		int offset = 0;
		while (offset < contentLength) {
			int n = in.read(body, offset, contentLength - offset);
			if (n == -1) break;
			offset += n;
		}
		if (offset < contentLength) {
			writeResponse(conn, error(null, RpcException.INVALID_REQUEST, "Incomplete request body"));
			return;
		}

		writeResponse(conn, handleJsonRpc(new String(body, StandardCharsets.UTF_8)));
	}

	/** One header line without its line break, or null at the end of the stream. */
	private static String readLine(InputStream in) throws IOException {
		ByteArrayOutputStream line = new ByteArrayOutputStream();
		int b = in.read();
		if (b == -1) return null;
		while (b != -1 && b != '\n') {
			if (b != '\r') line.write(b);
			b = in.read();
		}
		return line.toString("ISO-8859-1");
	}

	/** JSONObject writes every slash as \/, which can double the size of a base64 body. */
	static String encode(JSONObject json) {
		return json.toString().replace("\\/", "/");
	}

	// A null body is a notification: acknowledged at the HTTP layer with no content.
	private void writeResponse(LocalSocket conn, String json) throws Exception {
		OutputStream out = conn.getOutputStream();
		if (json == null) {
			out.write("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n".getBytes(StandardCharsets.UTF_8));
			out.flush();
			return;
		}
		byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
		String head = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
				+ "Content-Length: " + bytes.length + "\r\nConnection: close\r\n\r\n";
		out.write(head.getBytes(StandardCharsets.UTF_8));
		out.write(bytes);
		out.flush();
	}

	// Returns the response body, or null for a notification (no "id").
	private String handleJsonRpc(String body) {
		JSONObject request;
		try {
			request = new JSONObject(body);
		} catch (Exception e) {
			return error(null, RpcException.PARSE_ERROR, "Parse error: " + e.getMessage());
		}

		boolean isNotification = !request.has("id");
		Object id = request.opt("id");

		Object method = request.opt("method");
		if (!JSONRPC_VERSION.equals(request.optString("jsonrpc")) || !(method instanceof String) || ((String) method).isEmpty()) {
			return isNotification ? null : error(id, RpcException.INVALID_REQUEST, "Invalid Request");
		}

		Object rawParams = request.opt("params");
		if (rawParams != null && rawParams != JSONObject.NULL && !(rawParams instanceof JSONObject)) {
			return isNotification ? null : error(id, RpcException.INVALID_PARAMS, "Invalid params");
		}
		JSONObject params = rawParams instanceof JSONObject ? (JSONObject) rawParams : null;

		try {
			Object result = dispatcher.dispatch((String) method, params);
			return isNotification ? null : result(id, result);
		} catch (RpcException e) {
			return isNotification ? null : error(id, e.code, e.getMessage());
		} catch (Exception e) {
			Log.e(TAG, "Internal error", e);
			return isNotification ? null : error(id, RpcException.INTERNAL_ERROR, "Internal error: " + e.getMessage());
		}
	}

	private static String result(Object id, Object result) {
		try {
			return encode(new JSONObject()
					.put("jsonrpc", JSONRPC_VERSION)
					.put("id", id == null ? JSONObject.NULL : id)
					.put("result", result));
		} catch (Exception e) {
			return error(id, RpcException.INTERNAL_ERROR, "could not serialize result");
		}
	}

	private static String error(Object id, int code, String message) {
		try {
			return new JSONObject()
					.put("jsonrpc", JSONRPC_VERSION)
					.put("id", id == null ? JSONObject.NULL : id)
					.put("error", new JSONObject().put("code", code).put("message", message == null ? "" : message))
					.toString();
		} catch (Exception e) {
			return "{\"jsonrpc\":\"2.0\",\"id\":null,\"error\":{\"code\":-32603,\"message\":\"internal error\"}}";
		}
	}
}
