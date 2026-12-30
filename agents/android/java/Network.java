package com.mobilenext.mobilecli;

import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicLong;
import java.util.regex.Pattern;

/** Request routing and the handoff of paused requests between app threads and RPC threads. */
final class Network {
	private static final long REQUEST_TIMEOUT_MS = 60_000;
	private static final long POLL_TIMEOUT_MS = 30_000;
	private static final long POLL_GRACE_MS = 15_000;
	// Bounds requests paused and not yet answered; past it, requests proceed unchanged.
	private static final int MAX_PAUSED = 256;
	private static final int MAX_BODY_BYTES = 256 * 1024;
	// The daemon has the same limit for the body of an answer.
	private static final int MAX_FETCHED_BODY_BYTES = 4 << 20;
	// Bounds the response bodies being read together with those no poll has taken yet.
	private static final int MAX_HELD_BYTES = 16 << 20;
	private static final int MAX_FETCHED_EVENT_BYTES = 6 << 20;
	private static final int MAX_POLL_BYTES = 8 << 20;
	static final String ENDED = "interception ended before the request was answered";
	private static final Object LOCK = new Object();
	private static final AtomicLong IDS = new AtomicLong();
	private static final Map<String, Pause> PAUSED = new HashMap<>();
	private static final ArrayDeque<Event> EVENTS = new ArrayDeque<>();
	private static int heldBytes;
	private static List<Route> routes = new ArrayList<>();
	private static boolean enabled;
	/** Counts enable and disable calls, so that a poll from before one leaves later events alone. */
	private static int generation;
	private static int pollers;
	private static long lastPollEnd;

	/** What the app thread has to do next with a paused request. */
	static class Verdict {
		final String action;
		final JSONObject params;
		private Verdict(String action, JSONObject params) {
			this.action = action;
			this.params = params;
		}
	}

	private static final Verdict UNCHANGED = new Verdict("continue", new JSONObject());
	/**
	 * Ends a request that was fetched but not answered. It must not continue by itself: that
	 * could send a POST twice.
	 */
	private static final Verdict LOST = new Verdict("lost", new JSONObject());
	private static final Verdict CANCELLED = new Verdict("cancelled", new JSONObject());

	/** Sends the request, reports the response as an event, and leaves the request paused. */
	static final class Fetch extends Verdict {
		private final Pause pause;
		private final String id;
		private int heldBytes;
		private Fetch(Pause pause, String id, JSONObject params) {
			super("fetch", params);
			this.pause = pause;
			this.id = id;
		}
	}

	/** One paused request. The fields that change are guarded by LOCK. */
	static final class Pause {
		private final String id;
		private final boolean isRepeatable;
		private long deadline = System.currentTimeMillis() + REQUEST_TIMEOUT_MS;
		private Verdict verdict;
		/** From when it is asked for until its response was read. */
		private Fetch fetch;
		private boolean wasFetched;
		/** The one that says the request is paused. */
		private Event event;
		private Pause(String id, boolean isRepeatable) {
			this.id = id;
			this.isRepeatable = isRepeatable;
		}
	}

	static final class Event {
		final Pause pause;
		final JSONObject json;
		final int encodedBytes;
		final int heldBytes;
		private Event(Pause pause, JSONObject json, int encodedBytes, int heldBytes) {
			this.pause = pause;
			this.json = json;
			this.encodedBytes = encodedBytes;
			this.heldBytes = heldBytes;
		}
	}

	private static final class Route {
		final Pattern url;
		final String method;
		Route(Pattern url, String method) {
			this.url = url;
			this.method = method;
		}
		boolean matches(String requestUrl, String requestMethod) {
			return (method == null || method.equalsIgnoreCase(requestMethod))
				&& url.matcher(requestUrl).matches();
		}
	}

	private Network() { }

	static JSONObject enable(JSONObject params) throws Exception {
		JSONArray definitions = params == null ? null : params.optJSONArray("routes");
		if (definitions == null) {
			throw new RpcException(RpcException.INVALID_PARAMS, "routes must be an array");
		}
		List<Route> next = new ArrayList<>();
		for (int i = 0; i < definitions.length(); i++) {
			JSONObject definition = definitions.optJSONObject(i);
			if (definition == null) {
				throw new RpcException(RpcException.INVALID_PARAMS, "route must be an object");
			}
			String glob = JsonRpcSocketServer.requireParam(definition, "url");
			String method = definition.optString("method", null);
			next.add(new Route(NetworkGlob.compile(glob), method == null || method.isEmpty() ? null : method));
		}
		// An empty route list means intercept every request.
		if (next.isEmpty()) {
			next.add(new Route(Pattern.compile(".*", Pattern.DOTALL), null));
		}
		// installed on first use, not on attach: the JVMTI breakpoint it sets slows
		// the whole app down, which every other agent feature would pay for
		OkHttpHook.install();
		synchronized (LOCK) {
			releaseAllLocked();
			routes = next;
			enabled = true;
			generation++;
			lastPollEnd = System.currentTimeMillis();
			LOCK.notifyAll();
		}
		return ok();
	}

	static JSONObject poll(JSONObject params) throws JSONException {
		JSONArray batch = new JSONArray();
		long deadline = System.currentTimeMillis() + POLL_TIMEOUT_MS;
		synchronized (LOCK) {
			int started = generation;
			pollers++;
			try {
				while (enabled && generation == started && EVENTS.isEmpty()) {
					long remaining = deadline - System.currentTimeMillis();
					if (remaining <= 0) {
						break;
					}
					try { LOCK.wait(remaining); } catch (InterruptedException e) {
						Thread.currentThread().interrupt();
						break;
					}
				}
				int bytes = 1024; // for what goes around the events
				while (generation == started && !EVENTS.isEmpty()) {
					bytes += EVENTS.getFirst().encodedBytes + 1; // the comma
					if (bytes > MAX_POLL_BYTES && batch.length() > 0) {
						break; // the rest goes to the next poll
					}
					Event event = EVENTS.removeFirst();
					heldBytes -= event.heldBytes;
					batch.put(event.json);
				}
			} finally {
				pollers--;
				lastPollEnd = System.currentTimeMillis();
			}
		}
		return new JSONObject().put("events", batch);
	}

	static JSONObject continueRequest(JSONObject params) throws Exception {
		return decide(params, "continue");
	}

	static JSONObject fulfill(JSONObject params) throws Exception {
		int status = params == null ? 0 : params.optInt("status", 0);
		if (status < 100 || status > 599) {
			throw new RpcException(RpcException.INVALID_PARAMS, "status must be an HTTP status code");
		}
		return decide(params, "fulfill");
	}

	static JSONObject abort(JSONObject params) throws Exception {
		return decide(params, "abort");
	}

	static JSONObject disable(JSONObject params) throws JSONException {
		synchronized (LOCK) {
			enabled = false;
			generation++;
			routes = new ArrayList<>();
			releaseAllLocked();
		}
		return ok();
	}

	/**
	 * True if a request on this route would be paused. The interceptor checks this
	 * before reading the request body, so disabled or non-matching requests are not
	 * read at all — avoiding a needless body copy and a second writeTo that would
	 * corrupt a streaming upload whose body does not declare isOneShot/isDuplex.
	 */
	static boolean shouldPause(String method, String url) {
		synchronized (LOCK) {
			return enabled && matchesLocked(url, method) && PAUSED.size() < MAX_PAUSED;
		}
	}

	/**
	 * Pauses a request until await returns, or returns null if it has to proceed. This, await,
	 * hold, finishFetch and failFetch are called only by the OkHttp interceptor, on the app's
	 * request thread. isRepeatable is false when the body can be written only once.
	 */
	static Pause pause(String method, String url, JSONObject headers, byte[] body, boolean isRepeatable) {
		synchronized (LOCK) {
			if (!enabled || !matchesLocked(url, method) || PAUSED.size() >= MAX_PAUSED) {
				return null;
			}
			Pause pause = new Pause(Long.toString(IDS.incrementAndGet()), isRepeatable);
			JSONObject event = new JSONObject();
			try {
				event.put("type", "paused");
				event.put("requestId", pause.id);
				event.put("method", method);
				event.put("url", url);
				event.put("headers", headers);
				event.put("body", body == null ? JSONObject.NULL : Base64.encodeToString(
					body, 0, Math.min(body.length, MAX_BODY_BYTES), Base64.NO_WRAP));
				if (body != null && body.length > MAX_BODY_BYTES) {
					event.put("bodyTruncated", true);
				}
				event.put("stack", "okhttp");
			} catch (JSONException e) {
				return null;
			}
			PAUSED.put(pause.id, pause);
			pause.event = new Event(pause, event, encodedBytes(event), 0);
			EVENTS.addLast(pause.event);
			LOCK.notifyAll();
			return pause;
		}
	}

	/** Returns the answer to a paused request, or a Fetch to run before waiting again. */
	static Verdict await(Pause pause) {
		synchronized (LOCK) {
			while (pause.verdict == null && pause.fetch == null) {
				long now = System.currentTimeMillis();
				if (now >= pause.deadline || isAbandonedLocked(now)) {
					endUnansweredLocked(pause);
					break;
				}
				try { LOCK.wait(Math.min(pause.deadline - now, 1000)); } catch (InterruptedException e) {
					Thread.currentThread().interrupt();
					// something may have come in while this thread waited for the lock
					if (pause.verdict == null && pause.fetch == null) {
						endUnansweredLocked(pause);
					}
				}
			}
			if (pause.verdict == null) {
				pause.wasFetched = true;
				return pause.fetch;
			}
			return pause.verdict;
		}
	}

	/** OkHttp refuses to send a GET or HEAD with a body, such as that of the POST it was before. */
	static boolean becomesBodyless(JSONObject params) {
		String method = params.optString("method");
		return ("GET".equals(method) || "HEAD".equals(method))
			&& Base64.decode(params.optString("body"), Base64.DEFAULT).length == 0;
	}

	static JSONObject fetch(JSONObject params) throws Exception {
		String id = JsonRpcSocketServer.requireParam(params, "requestId");
		String fetchId = JsonRpcSocketServer.requireParam(params, "fetchId");
		checkBody(params);
		synchronized (LOCK) {
			Pause pause = pausedLocked(id);
			if (pause.fetch != null) {
				throw new RpcException(RpcException.INVALID_PARAMS, "a fetch is already running for request: " + id);
			}
			if (!pause.isRepeatable && !params.has("body") && !becomesBodyless(params)) {
				throw new RpcException(RpcException.INVALID_PARAMS, "request body can only be sent once: " + id);
			}
			pause.fetch = new Fetch(pause, fetchId, params);
			LOCK.notifyAll();
		}
		return ok();
	}

	/**
	 * Blocks until a fetch is over, and runs cancel if its request ends first without a
	 * response for the app. After a fulfill or continue the fetch has to end by itself,
	 * because OkHttp returns nothing to the app for a call that was cancelled.
	 */
	static void watch(Fetch fetch, Runnable cancel) {
		Pause pause = fetch.pause;
		synchronized (LOCK) {
			while (pause.fetch == fetch && pause.verdict == null) {
				if (isAbandonedLocked(System.currentTimeMillis())) {
					endUnansweredLocked(pause);
					break;
				}
				try { LOCK.wait(1000); } catch (InterruptedException e) {
					return;
				}
			}
			if (pause.fetch != fetch || !(pause.verdict == LOST || "abort".equals(pause.verdict.action))) {
				return;
			}
		}
		cancel.run();
	}

	/** Makes room for more of a response body, or throws when reading it has to stop. */
	static void hold(Fetch fetch, int bytes) throws IOException {
		synchronized (LOCK) {
			if (fetch.pause.verdict != null) {
				throw new IOException("the request was answered");
			}
			if (fetch.heldBytes + bytes > MAX_FETCHED_BODY_BYTES) {
				throw new IOException("response body is too large, the limit is " + MAX_FETCHED_BODY_BYTES + " bytes");
			}
			if (heldBytes + bytes > MAX_HELD_BYTES) {
				throw new IOException("too many fetched responses at once, the limit is " + MAX_HELD_BYTES + " bytes");
			}
			fetch.heldBytes += bytes;
			heldBytes += bytes;
		}
	}

	/** The event for the response of a fetch, for finishFetch. The body must have been held. */
	static Event responseEvent(Fetch fetch, JSONObject response, byte[] body) throws IOException, JSONException {
		JSONObject event = fetchedEvent(fetch);
		Iterator<String> names = response.keys();
		while (names.hasNext()) {
			String name = names.next();
			event.put(name, response.get(name));
		}
		event.put("body", "");
		String encodedBody = Base64.encodeToString(body, Base64.NO_WRAP);
		int bytes = encodedBytes(event) + encodedBody.length(); // base64 needs no escaping
		if (bytes > MAX_FETCHED_EVENT_BYTES) {
			throw new IOException("response is too large: " + bytes + " bytes encoded, the limit is "
				+ MAX_FETCHED_EVENT_BYTES);
		}
		event.put("body", encodedBody);
		return new Event(fetch.pause, event, bytes, fetch.heldBytes);
	}

	static void finishFetch(Fetch fetch, Event event) {
		synchronized (LOCK) {
			finishFetchLocked(fetch, event);
		}
	}

	/** Reports why a fetch has no response. isCancelled is true when the app gave up on the request. */
	static void failFetch(Fetch fetch, String error, boolean isCancelled) throws JSONException {
		JSONObject event = fetchedEvent(fetch).put("error", error);
		if (isCancelled) {
			event.put("canceled", true);
		}
		synchronized (LOCK) {
			finishFetchLocked(fetch, new Event(fetch.pause, event, encodedBytes(event), 0));
			if (isCancelled && fetch.pause.verdict == null) {
				endLocked(fetch.pause, CANCELLED);
			}
		}
	}

	private static JSONObject fetchedEvent(Fetch fetch) throws JSONException {
		return new JSONObject().put("type", "fetched").put("requestId", fetch.pause.id).put("fetchId", fetch.id);
	}

	/**
	 * Every fetch gets one event, unless its request is answered first or interception is
	 * turned off. If the request ended in another way, endUnansweredLocked reported it.
	 */
	private static void finishFetchLocked(Fetch fetch, Event event) {
		Pause pause = fetch.pause;
		heldBytes -= fetch.heldBytes;
		pause.fetch = null;
		if (pause.verdict == null) {
			pause.deadline = System.currentTimeMillis() + REQUEST_TIMEOUT_MS;
			heldBytes += event.heldBytes;
			EVENTS.addLast(event);
		}
		LOCK.notifyAll();
	}

	private static JSONObject decide(JSONObject params, String action) throws Exception {
		String id = JsonRpcSocketServer.requireParam(params, "requestId");
		checkBody(params);
		synchronized (LOCK) {
			Pause pause = pausedLocked(id);
			endLocked(pause, new Verdict(action, params));
			dropEventsLocked(pause);
		}
		return ok();
	}

	/** Checks the payload before it wakes the app thread. */
	private static void checkBody(JSONObject params) throws Exception {
		if (params.has("body") && !params.isNull("body")) {
			try { Base64.decode(params.getString("body"), Base64.DEFAULT); }
			catch (IllegalArgumentException e) {
				throw new RpcException(RpcException.INVALID_PARAMS, "body must be base64");
			}
		}
	}

	private static Pause pausedLocked(String id) throws RpcException {
		Pause pause = PAUSED.get(id);
		if (pause == null) {
			throw new RpcException(RpcException.INVALID_PARAMS, "request is not paused: " + id);
		}
		return pause;
	}

	/** True once no answer can arrive any more. */
	private static boolean isAbandonedLocked(long now) {
		return !enabled || (pollers == 0 && now - lastPollEnd >= POLL_GRACE_MS);
	}

	/** Ends a request nobody answered. Responses that were fetched for it stay in the queue. */
	private static void endUnansweredLocked(Pause pause) {
		endLocked(pause, pause.wasFetched ? LOST : UNCHANGED);
		EVENTS.remove(pause.event);
		if (pause.fetch != null) {
			try {
				JSONObject event = fetchedEvent(pause.fetch).put("error", ENDED);
				EVENTS.addLast(new Event(pause, event, encodedBytes(event), 0));
			} catch (JSONException e) {
				throw new IllegalStateException(e); // only for numbers that are not finite
			}
		}
	}

	private static void endLocked(Pause pause, Verdict verdict) {
		pause.verdict = verdict;
		PAUSED.remove(pause.id);
		LOCK.notifyAll();
	}

	private static void dropEventsLocked(Pause pause) {
		Iterator<Event> events = EVENTS.iterator();
		while (events.hasNext()) {
			Event event = events.next();
			if (event.pause == pause) {
				heldBytes -= event.heldBytes;
				events.remove();
			}
		}
	}

	private static int encodedBytes(JSONObject json) {
		return JsonRpcSocketServer.encode(json).getBytes(StandardCharsets.UTF_8).length;
	}

	private static boolean matchesLocked(String url, String method) {
		for (Route route : routes) {
			if (route.matches(url, method)) {
				return true;
			}
		}
		return false;
	}

	private static void releaseAllLocked() {
		for (Pause pause : new ArrayList<>(PAUSED.values())) {
			endUnansweredLocked(pause);
		}
		for (Event event : EVENTS) {
			heldBytes -= event.heldBytes;
		}
		EVENTS.clear();
		LOCK.notifyAll();
	}

	private static JSONObject ok() throws JSONException {
		return new JSONObject().put("status", "ok");
	}
}
