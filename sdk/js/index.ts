export interface NodosSDKConfig {
  endpoint: string;
  ingestKey: string;
  projectId: string;
  environment?: string;
  commitSha?: string;
  flushIntervalMs?: number;
}

interface RouteAgg {
  method: string;
  route: string;
  count: number;
  status_2xx: number;
  status_4xx: number;
  status_5xx: number;
  durations: number[];
}

export function createNodosMiddleware(cfg: NodosSDKConfig) {
  const routes = new Map<string, RouteAgg>();
  const startedAt = Date.now();
  const base = cfg.endpoint.replace(/\/+$/, "");

  const flush = async () => {
    if (!cfg.ingestKey || !base) return;
    const batchRoutes = Array.from(routes.values()).map((r) => {
      const sorted = [...r.durations].sort((a, b) => a - b);
      const pick = (p: number) =>
        sorted.length ? sorted[Math.floor((sorted.length - 1) * p)] : 0;
      return {
        method: r.method,
        route: r.route,
        count: r.count,
        status_2xx: r.status_2xx,
        status_4xx: r.status_4xx,
        status_5xx: r.status_5xx,
        p50_ms: pick(0.5),
        p95_ms: pick(0.95),
        p99_ms: pick(0.99),
      };
    });
    routes.clear();

    try {
      await fetch(`${base}/api/v1/ingest/telemetry`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Nodos-Key": cfg.ingestKey,
        },
        body: JSON.stringify({
          project_id: cfg.projectId,
          environment: cfg.environment ?? "production",
          commit_sha: cfg.commitSha ?? "",
          sent_at: new Date().toISOString(),
          heartbeat: {
            pid: typeof process !== "undefined" ? process.pid : 0,
            uptime_sec: Math.floor((Date.now() - startedAt) / 1000),
            memory_rss_mb:
              typeof process !== "undefined"
                ? Math.round((process.memoryUsage().rss / 1048576) * 100) / 100
                : 0,
          },
          route_stats: batchRoutes,
        }),
      });
    } catch {
      // Non-blocking telemetry: ignore transient network errors
    }
  };

  setInterval(flush, cfg.flushIntervalMs ?? 5000).unref?.();

  return function nodosExpressMiddleware(req: any, res: any, next: () => void) {
    const t0 = performance.now();
    res.on("finish", () => {
      const dur = performance.now() - t0;
      const routePath = req.route?.path ?? req.path ?? "/";
      const key = `${req.method} ${routePath}`;
      let agg = routes.get(key);
      if (!agg) {
        agg = {
          method: req.method,
          route: routePath,
          count: 0,
          status_2xx: 0,
          status_4xx: 0,
          status_5xx: 0,
          durations: [],
        };
        routes.set(key, agg);
      }
      agg.count++;
      if (res.statusCode >= 500) agg.status_5xx++;
      else if (res.statusCode >= 400) agg.status_4xx++;
      else agg.status_2xx++;
      if (agg.durations.length < 2000) agg.durations.push(dur);
    });
    next();
  };
}
