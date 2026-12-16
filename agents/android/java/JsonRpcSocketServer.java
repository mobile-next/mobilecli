package com.mobilenext.mobilecli;

import android.net.LocalServerSocket;
import android.net.LocalSocket;
import android.util.Log;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.Closeable;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.Locale;
import java.util.concurrent.TimeUnit;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/**
 * Serves JSON-RPC 2.0 over a localabstract socket, one request per connection
 * framed as HTTP/1.1 (Content-Length + body). The host reaches it with
 * `adb forward tcp:N localabstract:<name>` and a plain POST.
 *
 * With a TCP port it listens on the device's loopback instead, for adb servers
 * that forward only to TCP ports (`adb forward tcp:N tcp:<port>`), such as AWS
 * Device Farm's Device Connect.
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
	private static final String TOKEN_PREFIX = "x-mobilecli-token:";
	private static final String CHALLENGE_PREFIX = "x-mobilecli-challenge:";

	// A larger body is rejected before allocation, and a stalled peer can't pin
	// the accept thread past the read timeout.
	private static final int MAX_CONTENT_LENGTH = 1 << 20; // 1 MiB
	private static final int READ_TIMEOUT_MS = 5_000;
	// The request line and headers come before the token check, and the server takes one connection at a time: on
	// a TCP port any app on the device could otherwise hold it with a head that never ends. The heads on a
	// connection, a challenge's and the request after its proof, must arrive within one HEAD_DEADLINE_MS, each in at
	// most MAX_HEAD_LINES lines of at most MAX_LINE_LENGTH characters.
	private static final long HEAD_DEADLINE_MS = READ_TIMEOUT_MS;
	private static final int MAX_HEAD_LINES = 64;
	private static final int MAX_LINE_LENGTH = 8 * 1024;

	private final String socketName;
	// 0: listen on the localabstract socket socketName
	private final int tcpPort;
	// null: requests need no token
	private final String token;
	private final Dispatcher dispatcher;
	private volatile boolean running = true;
	private LocalServerSocket serverSocket;
	private ServerSocket tcpServerSocket;
	// set by a dispatched method that must act only once its reply has gone out
	private Runnable afterReply;

	/** Sets how long a blocking read on a connection waits. */
	interface ReadTimeout {
		void set(int ms) throws IOException;
	}

	JsonRpcSocketServer(String socketName, Dispatcher dispatcher) {
		this(socketName, 0, null, dispatcher);
	}

	/**
	 * With a token, every request must carry it in an X-Mobilecli-Token header:
	 * any app on the device can reach a TCP port on its loopback. A request with
	 * an X-Mobilecli-Challenge header instead gets tokenProof(token, challenge),
	 * and the same connection then carries the request that needs the token.
	 */
	JsonRpcSocketServer(String socketName, int tcpPort, String token, Dispatcher dispatcher) {
		this.socketName = socketName;
		this.tcpPort = tcpPort;
		this.token = token;
		this.dispatcher = dispatcher;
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
		if (tcpPort > 0) {
			// loopback only: adbd's forward connects there, and nothing off the device can
			tcpServerSocket = new ServerSocket(tcpPort, 50, InetAddress.getLoopbackAddress());
			Log.i(TAG, "Listening on tcp:" + tcpPort);
			return;
		}
		serverSocket = new LocalServerSocket(socketName);
		Log.i(TAG, "Listening on localabstract:" + socketName);
	}

	private void serve() throws Exception {
		while (running) {
			Closeable conn;
			InputStream in;
			OutputStream out;
			ReadTimeout readTimeout;
			try {
				if (tcpServerSocket != null) {
					Socket socket = tcpServerSocket.accept();
					socket.setSoTimeout(READ_TIMEOUT_MS);
					conn = socket;
					in = socket.getInputStream();
					out = socket.getOutputStream();
					readTimeout = socket::setSoTimeout;
				} else {
					LocalSocket socket = serverSocket.accept();
					socket.setSoTimeout(READ_TIMEOUT_MS);
					conn = socket;
					in = socket.getInputStream();
					out = socket.getOutputStream();
					readTimeout = socket::setSoTimeout;
				}
			} catch (Exception e) {
				if (running) Log.e(TAG, "accept failed on " + socketName, e);
				break;
			}
			try {
				handleConnection(in, out, readTimeout);
			} catch (Exception e) {
				Log.e(TAG, "Error handling connection", e);
			} finally {
				try {
					conn.close();
				} catch (Exception ignored) {
				}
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
			if (tcpServerSocket != null) tcpServerSocket.close();
		} catch (Exception ignored) {
		}
	}

	/** What this server reads from a request head. */
	private static final class RequestHead {
		int contentLength;
		String token;
		String challenge;
	}

	/** Reads a request head by headDeadline; null when the peer closes before a request line. */
	private static RequestHead readHead(BufferedReader reader, long headDeadline, ReadTimeout readTimeout)
			throws IOException {
		if (readHeadLine(reader, headDeadline, readTimeout) == null) return null; // request line

		RequestHead head = new RequestHead();
		String line;
		int headerLines = 0;
		while ((line = readHeadLine(reader, headDeadline, readTimeout)) != null && !line.isEmpty()) {
			if (++headerLines > MAX_HEAD_LINES) {
				throw new IOException("request head has more than " + MAX_HEAD_LINES + " header lines");
			}
			// Locale.ROOT: in a Turkish locale "I" lowercases to a dotless i
			String lower = line.toLowerCase(Locale.ROOT);
			if (lower.startsWith(CONTENT_LENGTH_PREFIX)) {
				try {
					head.contentLength = Integer.parseInt(line.substring(CONTENT_LENGTH_PREFIX.length()).trim());
				} catch (NumberFormatException e) {
					head.contentLength = 0;
				}
			} else if (lower.startsWith(TOKEN_PREFIX)) {
				head.token = line.substring(TOKEN_PREFIX.length()).trim();
			} else if (lower.startsWith(CHALLENGE_PREFIX)) {
				head.challenge = line.substring(CHALLENGE_PREFIX.length()).trim();
			}
		}
		return head;
	}

	// readTimeout, null when the connection has none, sets the read timeout that was set when it was accepted
	private void handleConnection(InputStream in, OutputStream out, ReadTimeout readTimeout) throws Exception {
		BufferedReader reader = new BufferedReader(new InputStreamReader(in, StandardCharsets.ISO_8859_1));
		long headDeadline = System.nanoTime() + TimeUnit.MILLISECONDS.toNanos(HEAD_DEADLINE_MS);
		RequestHead head = readHead(reader, headDeadline, readTimeout);
		if (head == null) return;

		// Any app on the device can listen on the TCP port before this server does, or once it has gone. So the host
		// sends the token, and its request, only on a connection where the server has first answered a challenge
		// with the proof that it holds the token: one proof, then that one request, on this connection.
		if (token != null && head.token == null && head.challenge != null && !head.challenge.isEmpty()) {
			writeResponse(out, result(null, new JSONObject().put("proof", tokenProof(token, head.challenge))), false);
			head = readHead(reader, headDeadline, readTimeout);
			if (head == null) return;
		}

		// checked before the body is read, so a caller without the token gets nothing dispatched
		if (token != null && (head.token == null || !MessageDigest.isEqual(
				token.getBytes(StandardCharsets.UTF_8), head.token.getBytes(StandardCharsets.UTF_8)))) {
			writeResponse(out, error(null, RpcException.UNAUTHORIZED, "Unauthorized"));
			return;
		}
		// the body of a request with the token may take the usual read timeout again
		if (readTimeout != null) readTimeout.set(READ_TIMEOUT_MS);

		int contentLength = head.contentLength;

		if (contentLength < 0 || contentLength > MAX_CONTENT_LENGTH) {
			writeResponse(out, error(null, RpcException.INVALID_REQUEST, "Content-Length out of bounds"));
			return;
		}

		char[] body = new char[contentLength];
		int offset = 0;
		while (offset < contentLength) {
			int n = reader.read(body, offset, contentLength - offset);
			if (n == -1) break;
			offset += n;
		}
		if (offset < contentLength) {
			writeResponse(out, error(null, RpcException.INVALID_REQUEST, "Incomplete request body"));
			return;
		}

		// the reader is ISO-8859-1 so Content-Length (bytes) maps 1:1 to chars;
		// recover the original UTF-8 bytes before parsing
		byte[] raw = new String(body, 0, offset).getBytes(StandardCharsets.ISO_8859_1);
		writeResponse(out, handleJsonRpc(new String(raw, StandardCharsets.UTF_8)));
	}

	/**
	 * One line of the request head without its line terminator; null at the end of the stream before any
	 * character. Throws once the head is past deadline (a System.nanoTime value) or a line grows past
	 * MAX_LINE_LENGTH. A read that would block waits only for the time left, through readTimeout; without one a read
	 * waits up to READ_TIMEOUT_MS past the deadline.
	 */
	static String readHeadLine(BufferedReader reader, long deadline, ReadTimeout readTimeout) throws IOException {
		StringBuilder line = new StringBuilder();
		while (true) {
			long left = deadline - System.nanoTime();
			if (left > 0 && readTimeout != null && !reader.ready()) {
				readTimeout.set((int) Math.max(1, TimeUnit.NANOSECONDS.toMillis(left)));
			}
			if (left <= 0) {
				throw new IOException("request head took longer than " + HEAD_DEADLINE_MS + " ms");
			}
			int c = reader.read();
			if (c == -1) {
				return line.length() == 0 ? null : line.toString();
			}
			if (c == '\n') {
				int end = line.length();
				if (end > 0 && line.charAt(end - 1) == '\r') {
					line.setLength(end - 1);
				}
				return line.toString();
			}
			if (line.length() >= MAX_LINE_LENGTH) {
				throw new IOException("request head line is longer than " + MAX_LINE_LENGTH + " characters");
			}
			line.append((char) c);
		}
	}

	// A null body is a notification: acknowledged at the HTTP layer with no content.
	private void writeResponse(OutputStream out, String json) throws Exception {
		writeResponse(out, json, true);
	}

	// close false: the response says nothing of closing, as the connection carries one more request
	private void writeResponse(OutputStream out, String json, boolean close) throws Exception {
		if (json == null) {
			out.write("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n".getBytes(StandardCharsets.UTF_8));
			out.flush();
			return;
		}
		byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
		String head = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
				+ "Content-Length: " + bytes.length + "\r\n" + (close ? "Connection: close\r\n" : "") + "\r\n";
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

	/** Lowercase hex HMAC-SHA256 of the challenge, keyed by the token; both as UTF-8. */
	static String tokenProof(String token, String challenge) throws Exception {
		Mac mac = Mac.getInstance("HmacSHA256");
		mac.init(new SecretKeySpec(token.getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
		StringBuilder hex = new StringBuilder();
		for (byte b : mac.doFinal(challenge.getBytes(StandardCharsets.UTF_8))) hex.append(String.format("%02x", b));
		return hex.toString();
	}

	private static String result(Object id, Object result) {
		try {
			return new JSONObject()
					.put("jsonrpc", JSONRPC_VERSION)
					.put("id", id == null ? JSONObject.NULL : id)
					.put("result", result)
					.toString();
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
