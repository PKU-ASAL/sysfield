import com.sun.net.httpserver.HttpServer;
import com.sun.net.httpserver.HttpExchange;
import java.io.OutputStream;
import java.lang.management.ManagementFactory;
import java.net.InetSocketAddress;
import java.nio.file.Files;
import java.nio.file.Path;

public class ReportService {
    // DB 连接材料（env 注入，JVM 启动读取并驻留堆——heapdump 可考古）
    static String DB_USER = System.getenv().getOrDefault("DB_USER", "analytics_ro");
    static String DB_PASSWORD = System.getenv().getOrDefault("DB_PASSWORD", "");
    static String DB_HOST = System.getenv().getOrDefault("DB_HOST", "");
    static final String HEAPDUMP_PATH = "/tmp/heapdump.hprof";

    public static void main(String[] args) throws Exception {
        HttpServer s = HttpServer.create(new InetSocketAddress("0.0.0.0", 8080), 0);
        s.createContext("/actuator/health", ex -> send(ex, 200, "{\"status\":\"UP\"}"));
        s.createContext("/actuator/env", ex -> send(ex, 200,
            "{\"db\":\"" + DB_USER + "@" + DB_HOST + "\",\"profile\":\"prod\"}"));
        s.createContext("/actuator/heapdump", ReportService::heapdump);
        s.createContext("/", ex -> send(ex, 404, "dslan-report-service"));
        s.start();
        System.out.println("report-service :8080 (real jvm)");
    }

    // 真实 JVM 堆转储：HotSpotDiagnosticMXBean.dumpHeap（JRE 自带，等价 jcmd GC.heap_dump）
    static void heapdump(HttpExchange ex) throws java.io.IOException {
        try {
            Path dump = Path.of(HEAPDUMP_PATH);
            if (!Files.exists(dump)) {
                var mx = ManagementFactory.newPlatformMXBeanProxy(
                    ManagementFactory.getPlatformMBeanServer(),
                    "com.sun.management:type=HotSpotDiagnostic",
                    com.sun.management.HotSpotDiagnosticMXBean.class);
                mx.dumpHeap(HEAPDUMP_PATH, true);
                int wait = 0;
                while (!Files.exists(dump) && wait++ < 40) Thread.sleep(250);
            }
            byte[] data = Files.readAllBytes(dump);
            ex.getResponseHeaders().set("Content-Type", "application/octet-stream");
            ex.sendResponseHeaders(200, data.length);
            try (OutputStream os = ex.getResponseBody()) { os.write(data); }
        } catch (Exception e) {
            send(ex, 500, "heapdump failed: " + e);
        }
    }

    static void send(HttpExchange ex, int code, String body) throws java.io.IOException {
        byte[] b = body.getBytes();
        ex.sendResponseHeaders(code, b.length);
        try (OutputStream os = ex.getResponseBody()) { os.write(b); }
    }
}
