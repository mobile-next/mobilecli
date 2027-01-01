package com.mobilenext.mobilecli;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;

import okhttp3.Call;
import okhttp3.Callback;
import okhttp3.Dispatcher;
import okhttp3.Headers;
import okhttp3.Interceptor;
import okhttp3.MediaType;
import okhttp3.OkHttp;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Proxy;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.Collection;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.Executors;
import java.util.concurrent.Semaphore;
import java.util.concurrent.TimeUnit;
import java.util.function.BooleanSupplier;

/**
 * Runs the interceptor in a real OkHttp client against a local server, on a desktop JVM.
 * Run it with "make test-network".
 */
public final class NetworkTest {
	private static final int MAX_FETCHED_BODY = 4 << 20;
	private static final String LOST = "mobilecli network: interception ended before the request was answered";
	private static final String CANCELLED = "the app cancelled the request or stopped waiting for it";
	/** How often the server got "METHOD path body". */
	private static final ConcurrentHashMap<String, Integer> SERVED = new ConcurrentHashMap<>();
	/** Paths that start with /slow answer once per permit. */
	private static final Semaphore SLOW = new Semaphore(0);
	private static final OkHttpClient CLIENT = client().build();
	private static String base;

	private NetworkTest() { }

	private static OkHttpClient.Builder client() {
		return new OkHttpClient.Builder()
			.readTimeout(20, TimeUnit.SECONDS)
			.dispatcher(new Dispatcher(Executors.newCachedThreadPool()))
			.addInterceptor(chain -> {
				try {
					return (Response) OkHttpHook.intercept(chain);
				} catch (IOException | RuntimeException e) {
					throw e;
				} catch (Throwable e) {
					throw new AssertionError(e);
				}
			});
	}

	// ─── Server ───────────────────────────────────────────────

	private static void serve(HttpExchange exchange) throws IOException {
		String path = exchange.getRequestURI().getPath();
		ByteArrayOutputStream received = new ByteArrayOutputStream();
		byte[] buffer = new byte[8192];
		for (int count; (count = exchange.getRequestBody().read(buffer)) != -1;) {
			received.write(buffer, 0, count);
		}
		String type = path.startsWith("/type") ? exchange.getRequestHeaders().getFirst("Content-Type") + " " : "";
		SERVED.merge((exchange.getRequestMethod() + " " + path + " " + type + received).trim(), 1, Integer::sum);
		int status = 200;
		byte[] body = "real".getBytes(StandardCharsets.UTF_8);
		if (path.startsWith("/slow")) {
			SLOW.acquireUninterruptibly();
		} else if (path.startsWith("/redirect")) {
			status = 302;
			exchange.getResponseHeaders().add("Location", "/real");
		} else if (path.startsWith("/size/")) {
			// every base64 character of these bytes is a slash, which JSONObject escapes
			body = new byte[Integer.parseInt(path.substring(6))];
			Arrays.fill(body, (byte) 0xff);
		} else if (path.startsWith("/large-headers")) {
			body = new byte[MAX_FETCHED_BODY];
			// OkHttp allows 256 KiB of headers, and a quote takes two bytes in json
			char[] quotes = new char[200_000];
			Arrays.fill(quotes, '"');
			exchange.getResponseHeaders().add("X-Large", new String(quotes));
		}
		exchange.getResponseHeaders().add("X-Real", "yes");
		exchange.getResponseHeaders().add("Set-Cookie", "a=1; Expires=Wed, 21 Oct 2037 07:28:00 GMT");
		exchange.getResponseHeaders().add("Set-Cookie", "b=2");
		exchange.getResponseHeaders().add("Vary", "A");
		exchange.getResponseHeaders().add("Vary", "B");
		exchange.sendResponseHeaders(status, body.length);
		exchange.getResponseBody().write(body);
		exchange.close();
	}

	private static void startServer() throws IOException {
		HttpServer server = HttpServer.create(new InetSocketAddress(InetAddress.getLoopbackAddress(), 0), 64);
		server.setExecutor(Executors.newCachedThreadPool());
		server.createContext("/", exchange -> {
			try {
				serve(exchange);
			} catch (IOException e) {
				exchange.close(); // the client gave up
			}
		});
		server.start();
		base = "http://127.0.0.1:" + server.getAddress().getPort();
	}

	// ─── Helpers ──────────────────────────────────────────────

	private static void check(boolean isTrue, Object otherwise) {
		if (!isTrue) {
			throw new AssertionError(String.valueOf(otherwise));
		}
	}

	private static void equal(Object expected, Object actual) {
		check(expected.equals(actual), "expected " + expected + ", got " + actual);
	}

	private static void waitUntil(String what, BooleanSupplier condition) throws Exception {
		long deadline = System.currentTimeMillis() + 10_000;
		while (!condition.getAsBoolean()) {
			check(System.currentTimeMillis() < deadline, "timed out waiting for " + what);
			Thread.sleep(5);
		}
	}

	private static int timesServed(String request) {
		return SERVED.getOrDefault(request, 0);
	}

	private static List<JSONObject> poll() throws Exception {
		JSONArray events = Network.poll(null).getJSONArray("events");
		List<JSONObject> list = new ArrayList<>();
		for (int i = 0; i < events.length(); i++) {
			list.add(events.getJSONObject(i));
		}
		return list;
	}

	private static JSONObject nextEvent() throws Exception {
		List<JSONObject> events = poll();
		check(events.size() == 1, "expected one event, got " + events);
		return events.get(0);
	}

	/** Waits for events the agent has queued, without taking them like a poll does. */
	private static void waitForQueuedEvents(int count) throws Exception {
		Object lock = networkField("LOCK");
		Collection<?> events = (Collection<?>) networkField("EVENTS");
		waitUntil(count + " queued events", () -> {
			synchronized (lock) {
				return events.size() == count;
			}
		});
	}

	private static Object networkField(String name) throws Exception {
		Field field = Network.class.getDeclaredField(name);
		field.setAccessible(true);
		return field.get(null);
	}

	private static RequestBody text(String body) {
		return RequestBody.create(MediaType.parse("text/plain"), body);
	}

	/** A request of the app that is paused, and what the app receives in the end. */
	private static final class AppRequest {
		final Call call;
		final String id;
		final CompletableFuture<String> body = new CompletableFuture<>();
		volatile int status;
		volatile Headers headers;

		AppRequest(OkHttpClient client, String path, RequestBody requestBody) throws Exception {
			Request.Builder request = new Request.Builder().url(base + path);
			if (requestBody != null) {
				request.post(requestBody);
			}
			call = client.newCall(request.build());
			call.enqueue(new Callback() {
				@Override public void onFailure(Call failed, IOException e) {
					body.completeExceptionally(e);
				}
				@Override public void onResponse(Call succeeded, Response response) throws IOException {
					status = response.code();
					headers = response.headers();
					body.complete(response.body().string());
				}
			});
			id = nextEvent().getString("requestId");
		}

		AppRequest(String path, String requestBody) throws Exception {
			this(CLIENT, path, requestBody == null ? null : text(requestBody));
		}

		JSONObject params() throws Exception {
			return new JSONObject().put("requestId", id);
		}

		void startFetch(String fetchId, JSONObject overrides) throws Exception {
			Network.fetch(overrides.put("requestId", id).put("fetchId", fetchId));
		}

		JSONObject fetch(String fetchId, JSONObject overrides) throws Exception {
			startFetch(fetchId, overrides);
			JSONObject event = nextEvent();
			equal("fetched " + id + " " + fetchId,
				event.get("type") + " " + event.get("requestId") + " " + event.get("fetchId"));
			return event;
		}

		JSONObject fetch(String fetchId) throws Exception {
			return fetch(fetchId, new JSONObject());
		}

		void fulfill(int answer) throws Exception {
			Network.fulfill(params().put("status", answer));
		}

		void abort() throws Exception {
			Network.abort(params());
			equal("mobilecli network abort: failed", error());
		}

		String body() throws Exception {
			return body.get(10, TimeUnit.SECONDS);
		}

		String error() throws Exception {
			try {
				return "no error but " + body();
			} catch (ExecutionException e) {
				return e.getCause().getMessage();
			}
		}
	}

	private interface Refused {
		void run() throws Exception;
	}

	private static void refuses(String message, Refused call) throws Exception {
		try {
			call.run();
		} catch (RpcException e) {
			equal(message, e.getMessage());
			return;
		}
		throw new AssertionError("not refused: " + message);
	}

	private static byte[] bodyOf(JSONObject event) throws Exception {
		check(event.has("body"), event.opt("error"));
		return Base64.getDecoder().decode(event.getString("body"));
	}

	private static AppRequest pauseWithRunningFetch(OkHttpClient client, String path) throws Exception {
		AppRequest app = new AppRequest(client, path, text("x"));
		app.startFetch("a", new JSONObject());
		waitUntil("the server to get the fetch", () -> timesServed("POST " + path + " x") == 1);
		return app;
	}

	// ─── Tests ────────────────────────────────────────────────

	private static void testFetchReturnsTheResponseAndKeepsTheRequestPaused() throws Exception {
		AppRequest app = new AppRequest("/post", "hello");
		JSONObject event = app.fetch("a");
		equal(base + "/post", event.getString("url"));
		equal(200, event.getInt("status"));
		equal("OK", event.getString("statusText"));
		equal("real", new String(bodyOf(event), StandardCharsets.UTF_8));
		JSONObject headers = event.getJSONObject("headers");
		equal("yes", headers.getString("X-real"));
		equal("A, B", headers.getString("Vary"));
		String cookies = headers.getString("Set-cookie");
		equal("a=1; Expires=Wed, 21 Oct 2037 07:28:00 GMT\nb=2", cookies);
		check(!app.body.isDone(), "the app must not see the response");

		event = app.fetch("b", new JSONObject().put("url", base + "/other").put("method", "PUT").put("body", "Ynll"));
		equal(base + "/other", event.getString("url"));
		Network.fulfill(app.params().put("status", 201).put("body", "bW9jaw==")
			.put("headers", new JSONObject().put("set-cookie", cookies)));
		equal("mock", app.body());
		equal(201, app.status);
		equal(Arrays.asList(cookies.split("\n")), app.headers.values("Set-Cookie"));
		equal(1, timesServed("POST /post hello"));
		equal(1, timesServed("PUT /other bye"));
	}

	private static void testOverridesOfMethodAndContentType() throws Exception {
		JSONObject html = new JSONObject().put("Content-Type", "text/html");
		AppRequest app = new AppRequest("/type", "hello");
		// a GET has no body, also when the request had one or the new one is empty
		equal(200, app.fetch("a", new JSONObject().put("method", "GET")).optInt("status"));
		equal(200, app.fetch("b", new JSONObject().put("method", "GET").put("body", "")).optInt("status"));
		equal(200, app.fetch("e", new JSONObject().put("method", "GET").put("body", "\n")).optInt("status"));
		equal(3, timesServed("GET /type null"));
		equal(200, app.fetch("c", new JSONObject().put("headers", html)).optInt("status"));
		equal(1, timesServed("POST /type text/html hello"));
		equal(200, app.fetch("d", new JSONObject().put("body", "Ynll")).optInt("status"));
		equal(1, timesServed("POST /type text/plain; charset=utf-8 bye"));
		Network.continueRequest(app.params().put("method", "PUT").put("headers", html).put("body", "Ynll"));
		equal("real", app.body());
		equal(1, timesServed("PUT /type text/html bye"));

		// nor the length of the body it had, or the server would wait for it
		Call withLength = CLIENT.newCall(new Request.Builder().url(base + "/length").header("Content-Length", "5").post(text("hello")).build());
		CompletableFuture<String> answered = new CompletableFuture<>();
		withLength.enqueue(new Callback() {
			@Override public void onFailure(Call failed, IOException e) {
				answered.completeExceptionally(e);
			}
			@Override public void onResponse(Call succeeded, Response response) throws IOException {
				answered.complete(response.body().string());
			}
		});
		Network.continueRequest(new JSONObject().put("requestId", nextEvent().getString("requestId")).put("method", "GET"));
		equal("real", answered.get(10, TimeUnit.SECONDS));

		// and a POST has one, also when the request had none
		app = new AppRequest("/type/get", null);
		Network.continueRequest(app.params().put("method", "POST"));
		equal("real", app.body());
		equal(1, timesServed("POST /type/get null"));

		app = new AppRequest(CLIENT, "/type/large", text(new String(new char[256 * 1024 + 1])));
		check(app.fetch("a", new JSONObject().put("headers", html)).getString("error").startsWith("the content-type of a body"), app.id);
		app.abort();
	}

	private static void testFetchFollowsRedirects() throws Exception {
		AppRequest app = new AppRequest("/redirect", null);
		JSONObject event = app.fetch("a");
		equal(base + "/real", event.getString("url"));
		equal(200, event.getInt("status"));
		Network.continueRequest(app.params());
		equal("real", app.body());
	}

	private static void testFailedFetchCanBeAnswered() throws Exception {
		AppRequest app = new AppRequest("/down", null);
		JSONObject event = app.fetch("a", new JSONObject().put("url", "http://127.0.0.1:1/"));
		check(event.getString("error").contains("127.0.0.1"), event);
		check(!event.has("status") && !event.has("body") && !event.has("canceled"), event);
		// OkHttp refuses these with exceptions that are not an IOException
		check(app.fetch("b", new JSONObject().put("url", "nonsense")).has("error"), "a bad url");
		check(app.fetch("c", new JSONObject().put("body", "Ynll")).has("error"), "a GET with a body");
		app.fulfill(503);
		equal("", app.body());
		equal(503, app.status);
	}

	private static void testFetchLimits() throws Exception {
		AppRequest app = new AppRequest("/limits", null);
		String largestPath = "/size/" + MAX_FETCHED_BODY;
		equal(MAX_FETCHED_BODY, bodyOf(app.fetch("a", new JSONObject().put("url", base + largestPath))).length);
		equal("response body is too large, the limit is 4194304 bytes",
			app.fetch("b", new JSONObject().put("url", base + "/size/" + (MAX_FETCHED_BODY + 1))).getString("error"));
		check(app.fetch("headers", new JSONObject().put("url", base + "/large-headers")).has("body"),
			"the headers OkHttp allows fit next to the largest body");

		// four of the largest responses fit in the agent while nobody polls, and the fifth does not
		List<AppRequest> apps = new ArrayList<>(Arrays.asList(app));
		while (apps.size() < 5) {
			apps.add(new AppRequest("/limits", null));
		}
		for (int i = 0; i < apps.size(); i++) {
			apps.get(i).startFetch("c", new JSONObject().put("url", base + largestPath));
			waitForQueuedEvents(i + 1);
		}
		List<JSONObject> events = new ArrayList<>();
		while (events.size() < apps.size()) {
			// two of the largest are over the 8 MiB that one poll returns
			List<JSONObject> page = poll();
			equal(events.size() < 3 ? 1 : 2, page.size());
			events.addAll(page);
		}
		for (int i = 0; i < events.size(); i++) {
			equal(apps.get(i).id, events.get(i).getString("requestId"));
			equal(i < 4 ? "" : "too many fetched responses at once, the limit is 16777216 bytes",
				events.get(i).optString("error"));
		}
		// and there is room again once they were taken
		check(app.fetch("d", new JSONObject().put("url", base + largestPath)).has("body"), "room again");
		for (AppRequest each : apps) {
			each.abort();
		}
	}

	private static void testAnswersDuringAFetch() throws Exception {
		AppRequest fulfilled = pauseWithRunningFetch(CLIENT, "/slow/fulfill");
		refuses("a fetch is already running for request: " + fulfilled.id,
			() -> fulfilled.startFetch("b", new JSONObject()));
		fulfilled.fulfill(202);
		Thread.sleep(100);
		check(!fulfilled.body.isDone(), "OkHttp can only return once the fetch is over");
		SLOW.release();
		equal("", fulfilled.body());
		equal(202, fulfilled.status);
		refuses("request is not paused: " + fulfilled.id, () -> fulfilled.startFetch("b", new JSONObject()));

		// the answer also wins when the fetch fails after it
		AppRequest failed = pauseWithRunningFetch(client().readTimeout(1, TimeUnit.SECONDS).build(), "/slow/fails");
		failed.fulfill(203);
		equal("", failed.body());
		equal(203, failed.status);

		pauseWithRunningFetch(CLIENT, "/slow/abort").abort(); // the server has not replied yet

		// an explicit continue sends the request again
		AppRequest continued = pauseWithRunningFetch(CLIENT, "/slow/continue");
		Network.continueRequest(continued.params().put("url", base + "/continued"));
		SLOW.release(3); // also for the two requests that were given up
		equal("real", continued.body());
		equal(1, timesServed("POST /continued x"));

		// the results of all these were dropped, so the next event is the next request
		new AppRequest("/next", null).abort();
	}

	private static void testAppStopsWaitingDuringAFetch() throws Exception {
		AppRequest cancelled = pauseWithRunningFetch(CLIENT, "/slow/cancel");
		cancelled.call.cancel();
		JSONObject event = nextEvent();
		equal("a", event.getString("fetchId"));
		equal(CANCELLED, event.getString("error"));
		equal(true, event.get("canceled"));
		equal("Canceled", cancelled.error());
		refuses("request is not paused: " + cancelled.id, () -> cancelled.fulfill(200));

		AppRequest late = pauseWithRunningFetch(client().callTimeout(1, TimeUnit.SECONDS).build(), "/slow/timeout");
		equal(CANCELLED, nextEvent().getString("error"));
		equal("timeout", late.error());

		// a response that nobody has polled yet is not lost with the request
		AppRequest cancelledLater = new AppRequest("/cancelled-later", "x");
		cancelledLater.startFetch("a", new JSONObject());
		waitForQueuedEvents(1);
		cancelledLater.call.cancel();
		check(nextEvent().has("body"), "the response");
		Network.abort(cancelledLater.params());
	}

	private static void testBodyThatCanOnlyBeSentOnce() throws Exception {
		AppRequest app = new AppRequest(CLIENT, "/once", new RequestBody() {
			@Override public MediaType contentType() {
				return MediaType.parse("text/plain");
			}
			@Override public boolean isOneShot() {
				return true;
			}
			@Override public void writeTo(okio.BufferedSink sink) throws IOException {
				sink.writeUtf8("once");
			}
		});
		refuses("request body can only be sent once: " + app.id, () -> app.startFetch("a", new JSONObject()));
		equal(200, app.fetch("b", new JSONObject().put("body", "Ynll")).getInt("status"));
		equal(1, timesServed("POST /once bye"));
		equal(200, app.fetch("c", new JSONObject().put("method", "GET")).optInt("status"));
		Network.continueRequest(app.params());
		equal("real", app.body());
		equal(1, timesServed("POST /once once"));
	}

	private static void testInterceptionEndsAfterAFetch() throws Exception {
		// before a fetch the request continues
		AppRequest untouched = new AppRequest("/ends", "untouched");
		AppRequest done = new AppRequest("/ends", "done");
		done.fetch("a");
		AppRequest running = pauseWithRunningFetch(CLIENT, "/slow/disable");
		Network.disable(null);
		equal("real", untouched.body());
		equal(LOST, done.error());
		equal(LOST, running.error());
		equal(1, timesServed("POST /ends done"));
		equal(1, timesServed("POST /slow/disable x"));
		enable();
	}

	/** Takes the 15 seconds after which the agent decides that nobody polls any more. */
	private static void testPollerIsLostAfterAFetch() throws Exception {
		AppRequest done = new AppRequest("/lost", "done");
		done.fetch("a");
		AppRequest running = pauseWithRunningFetch(CLIENT, "/slow/lost");
		Thread.sleep(16_500);
		equal(LOST, done.error());
		equal(LOST, running.error());
		equal(1, timesServed("POST /lost done"));
		equal(1, timesServed("POST /slow/lost x"));
		// a client that comes back still gets the event of the fetch that was running
		JSONObject event = nextEvent();
		equal(running.id, event.getString("requestId"));
		equal("interception ended before the request was answered", event.getString("error"));
		check(!event.has("canceled"), event);
	}

	private static void enable() throws Exception {
		Network.enable(new JSONObject().put("routes", new JSONArray()));
	}

	/**
	 * The JVMTI agent puts the interceptor in the list that interceptors() returns, also in
	 * clients that exist already. So OkHttp has to have that getter and field, and read the list
	 * again for every call.
	 */
	private static void testInterceptorCanBeAddedToAnExistingClient() throws Exception {
		Field field = OkHttpClient.class.getDeclaredField("interceptors");
		check(field.getType() == List.class, "the type of the field");
		check(OkHttpClient.class.getMethod("interceptors").getReturnType() == List.class, "the type of the getter");

		OkHttpClient existing = new OkHttpClient();
		try (Response response = existing.newCall(new Request.Builder().url(base + "/existing").build()).execute()) {
			equal("real", response.body().string());
		}
		Constructor<?> handler = Class.forName("com.mobilenext.mobilecli.OkHttpHook$Handler").getDeclaredConstructor();
		handler.setAccessible(true);
		List<Object> interceptors = new ArrayList<>(existing.interceptors());
		interceptors.add(Proxy.newProxyInstance(Interceptor.class.getClassLoader(),
			new Class<?>[]{Interceptor.class}, (InvocationHandler) handler.newInstance()));
		field.setAccessible(true);
		field.set(existing, interceptors);

		AppRequest app = new AppRequest(existing, "/existing", null);
		app.fulfill(201);
		app.body();
		equal(201, app.status);
		equal(1, timesServed("GET /existing"));
	}

	private static void runAll() throws Exception {
		startServer();
		enable();
		testInterceptorCanBeAddedToAnExistingClient();
		testFetchReturnsTheResponseAndKeepsTheRequestPaused();
		testOverridesOfMethodAndContentType();
		testFetchFollowsRedirects();
		testFailedFetchCanBeAnswered();
		testFetchLimits();
		testAnswersDuringAFetch();
		testAppStopsWaitingDuringAFetch();
		testBodyThatCanOnlyBeSentOnce();
		testInterceptionEndsAfterAFetch();
		testPollerIsLostAfterAFetch();
	}

	/** Exits either way, because the threads of the server would keep the process alive. */
	public static void main(String[] args) {
		try {
			check(args.length == 0 || args[0].equals(OkHttp.VERSION), "this is OkHttp " + OkHttp.VERSION);
			runAll();
		} catch (Throwable e) {
			e.printStackTrace();
			System.exit(1);
		}
		System.out.println("all tests passed");
		System.exit(0);
	}
}
