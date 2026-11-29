package com.qinshu.ime.smart

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import com.qinshu.ime.config.PrefsManager
import com.qinshu.ime.engine.UserDictStore
import org.json.JSONArray
import org.json.JSONObject
import java.io.OutputStreamWriter
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.HttpURLConnection
import java.net.Inet4Address
import java.net.InetAddress
import java.net.NetworkInterface
import java.net.SocketTimeoutException
import java.net.URL
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec
import kotlin.concurrent.thread

/**
 * 局域网零监听、每日单次增量自动同步器（纯原生 SDK，零第三方依赖）。
 *
 * 三段式门控策略：
 * 1. 成功才锁全天：只要连上电脑完成检查（有增量同步或无增量跳过），即写入 lanLastSuccessDate = 今天，
 *    当天在任何网络下都不再触发，次日跨天再检。
 * 2. 切网立即重置：通过 activeNetwork.networkHandle（无需定位权限）识别 Wi-Fi 切换（如家里 -> 公司），
 *    切换局域网后立即清零扑空冷却并在首次打字时重新检查。
 * 3. 退避重试解决晚开电脑：同一局域网未找到电脑时，按 15 分钟 -> 60 分钟退避重试（单网每日最多 3 次），
 *    仅在用户实际打字唤醒输入法时顺手执行，0 后台监听、0 额外常驻内存。
 */
object LanSyncManager {

    private const val DEFAULT_HTTP_PORT = 47891
    private const val DEFAULT_UDP_PORT = 47890
    private const val DISCOVER_PREFIX = "QINSHU_DISCOVER:"
    private const val CONNECT_TIMEOUT_MS = 850
    private const val READ_TIMEOUT_MS = 2500
    private const val UDP_TIMEOUT_MS = 850

    const val MAX_MISSES_PER_NET = 3
    private const val FIRST_RETRY_COOLDOWN_MS = 15L * 60_000L
    private const val SECOND_RETRY_COOLDOWN_MS = 60L * 60_000L

    private val running = AtomicBoolean(false)

    data class SyncResult(val ok: Boolean, val message: String)

    private data class PeerEndpoint(
        val ip: String,
        val port: Int,
        val serverId: String = "",
        val serverName: String = "",
    )

    private data class PeekInfo(
        val serverId: String,
        val serverName: String,
        val serverSeq: Long,
        val serverPulledSeq: Long,
        val hasDelta: Boolean,
    )

    fun todayString(): String = SimpleDateFormat("yyyy-MM-dd", Locale.US).format(Date())

    /**
     * 在 QinShuImeService.onStartInputView() 中调用：
     * 主线程仅做极轻门控判断（< 0.05ms），绝不阻塞打字。
     */
    fun tryDailyAutoSync(context: Context, prefs: PrefsManager, userStore: UserDictStore) {
        if (!prefs.lanSyncEnabled) return
        val pin = prefs.lanSyncPin.trim()
        if (pin.isEmpty()) return

        val today = todayString()
        // 1. 今日已成功连上电脑检查/同步过 -> 当天彻底休眠
        if (prefs.lanLastSuccessDate == today) return

        // 2. 仅在 Wi-Fi / 以太网局域网下触发，同时拿到当前网络唯一句柄（切 Wi-Fi 会自动变化）
        val netHandle = getActiveWifiHandle(context) ?: return

        // 3. 同一局域网下的退避冷却检查（切网后 netHandle 变化，会自动跳过此处冷却立即重查）
        val nowMs = System.currentTimeMillis()
        if (prefs.lanMissDate == today && prefs.lanMissNetHandle == netHandle) {
            val misses = prefs.lanMissCount
            if (misses >= MAX_MISSES_PER_NET) return
            if (misses > 0) {
                val cooldown = if (misses == 1) FIRST_RETRY_COOLDOWN_MS else SECOND_RETRY_COOLDOWN_MS
                if (nowMs - prefs.lanLastMissMs < cooldown) return
            }
        }

        if (!running.compareAndSet(false, true)) return

        val appCtx = context.applicationContext
        thread(name = "qinshu-lan-sync", isDaemon = true) {
            try {
                val res = executeSync(appCtx, prefs, userStore, pin)
                if (res.ok) {
                    prefs.lanLastSuccessDate = today
                    prefs.lanMissCount = 0
                } else {
                    recordMiss(prefs, today, netHandle)
                }
                prefs.lanLastSyncSummary = "$today ${res.message}"
            } catch (e: Exception) {
                recordMiss(prefs, today, netHandle)
                prefs.lanLastSyncSummary = "$today 检查异常：${e.message ?: "网络不可达"}"
            } finally {
                running.set(false)
            }
        }
    }

    private fun recordMiss(prefs: PrefsManager, today: String, netHandle: Long) {
        if (prefs.lanMissDate != today || prefs.lanMissNetHandle != netHandle) {
            prefs.lanMissDate = today
            prefs.lanMissNetHandle = netHandle
            prefs.lanMissCount = 1
        } else {
            prefs.lanMissCount = (prefs.lanMissCount + 1).coerceAtMost(MAX_MISSES_PER_NET)
        }
        prefs.lanLastMissMs = System.currentTimeMillis()
    }

    /**
     * 设置页「立即手动同步」入口（不受今日门控或冷却限制，便于首次配对或临时同步）。
     */
    fun syncNowManual(context: Context, prefs: PrefsManager, userStore: UserDictStore): SyncResult {
        val pin = prefs.lanSyncPin.trim()
        if (pin.isEmpty()) {
            return SyncResult(false, "请先填写电脑端 6 位配对码")
        }
        val netHandle = getActiveWifiHandle(context)
            ?: return SyncResult(false, "当前未连接 Wi-Fi 局域网")
        if (!running.compareAndSet(false, true)) {
            return SyncResult(false, "正在同步中，请稍候")
        }
        return try {
            val today = todayString()
            val res = executeSync(context.applicationContext, prefs, userStore, pin)
            if (res.ok) {
                prefs.lanLastSuccessDate = today
                prefs.lanMissCount = 0
            } else {
                recordMiss(prefs, today, netHandle)
            }
            prefs.lanLastSyncSummary = "$today ${res.message}"
            res
        } catch (e: Exception) {
            val msg = "同步失败：${e.message ?: "连接异常"}"
            prefs.lanLastSyncSummary = "${todayString()} $msg"
            SyncResult(false, msg)
        } finally {
            running.set(false)
        }
    }

    private fun executeSync(
        context: Context,
        prefs: PrefsManager,
        userStore: UserDictStore,
        pin: String,
    ): SyncResult {
        val deviceId = prefs.getOrCreateDeviceId()
        val deviceName = "${Build.MANUFACTURER} ${Build.MODEL}".trim()
        val localSeq = userStore.getLocalSeq()
        val pulledSeq = prefs.lanLastPulledSeq

        // 1. 优先尝试已配置/缓存的电脑 IP 直连预检；失败后再发 1 次 UDP 局域网发现
        var endpoint: PeerEndpoint? = null
        var peek: PeekInfo? = null

        val cachedIp = prefs.lanPeerIp.trim()
        val cachedPort = prefs.lanPeerPort
        if (cachedIp.isNotEmpty()) {
            val ep = PeerEndpoint(cachedIp, cachedPort)
            peek = runCatching { httpPeek(ep, pin, deviceId, localSeq, pulledSeq) }.getOrNull()
            if (peek != null) {
                endpoint = ep
            }
        }

        if (endpoint == null || peek == null) {
            val discovered = discoverPeerViaUdp(pin)
                ?: return SyncResult(false, "当前局域网未找到电脑（切网或冷却后将重试）")
            endpoint = discovered
            peek = httpPeek(discovered, pin, deviceId, localSeq, pulledSeq)
            prefs.lanPeerIp = discovered.ip
            prefs.lanPeerPort = discovered.port
        }

        // 若更换了新的电脑（serverId 变更），重置拉取水位线以触发首次全量合并
        var effectivePulledSeq = pulledSeq
        if (prefs.lanPeerId.isNotEmpty() && prefs.lanPeerId != peek.serverId) {
            effectivePulledSeq = 0L
            prefs.lanLastPulledSeq = 0L
            prefs.lanLastPushedSeq = 0L
        }
        prefs.lanPeerId = peek.serverId

        // 2. 双端均无增量词 -> 直接结束，不传输词库
        if (!peek.hasDelta && effectivePulledSeq > 0L) {
            return SyncResult(true, "已连接 ${peek.serverName}，双端无新增词（跳过拷贝）")
        }

        // 3. 有增量 -> 导出本机自电脑上次已收水位线以来的增量，发往电脑一次性双向交换
        val sinceForUpload = if (effectivePulledSeq == 0L) 0L else peek.serverPulledSeq
        val outgoingOps = if (sinceForUpload <= 0L) {
            userStore.exportFullSnapshotOps()
        } else {
            userStore.exportDeltaOps(sinceForUpload)
        }

        val reqJson = JSONObject().apply {
            put("device_id", deviceId)
            put("device_name", deviceName)
            put("client_seq", localSeq)
            put("client_pulled_seq", effectivePulledSeq)
            put("ops", outgoingOps)
        }

        val respJson = httpPostDelta(endpoint, pin, reqJson.toString())
        val remoteOps = respJson.optJSONArray("ops") ?: JSONArray()
        val appliedLocal = userStore.mergeRemoteOps(remoteOps)
        val appliedRemote = respJson.optInt("applied_from_peer", 0)
        val newServerSeq = respJson.optLong("server_seq", peek.serverSeq)

        prefs.lanLastPulledSeq = newServerSeq
        prefs.lanLastPushedSeq = localSeq
        prefs.lastSyncTimeMs = System.currentTimeMillis()

        val peerName = respJson.optString("server_name", peek.serverName).ifBlank { endpoint.ip }
        return SyncResult(
            true,
            "已与 $peerName 同步（上传 ${outgoingOps.length()} 条 / 接收 $appliedLocal 条，电脑合入 $appliedRemote 条）",
        )
    }

    private fun discoverPeerViaUdp(pin: String): PeerEndpoint? {
        val payload = (DISCOVER_PREFIX + groupHash(pin)).toByteArray(StandardCharsets.UTF_8)
        val targets = collectBroadcastAddresses()
        DatagramSocket().use { sock ->
            sock.broadcast = true
            sock.soTimeout = UDP_TIMEOUT_MS
            for (addr in targets) {
                runCatching {
                    sock.send(DatagramPacket(payload, payload.size, addr, DEFAULT_UDP_PORT))
                }
            }
            val buf = ByteArray(512)
            val pkt = DatagramPacket(buf, buf.size)
            val deadline = System.currentTimeMillis() + UDP_TIMEOUT_MS
            while (System.currentTimeMillis() < deadline) {
                try {
                    sock.receive(pkt)
                    val text = String(pkt.data, 0, pkt.length, StandardCharsets.UTF_8).trim()
                    val obj = runCatching { JSONObject(text) }.getOrNull() ?: continue
                    if (obj.optString("app") != "qinshu-ime") continue
                    val port = obj.optInt("http_port", DEFAULT_HTTP_PORT)
                    val ip = pkt.address?.hostAddress ?: continue
                    return PeerEndpoint(
                        ip = ip,
                        port = port,
                        serverId = obj.optString("server_id", ""),
                        serverName = obj.optString("server_name", ip),
                    )
                } catch (_: SocketTimeoutException) {
                    break
                }
            }
        }
        return null
    }

    private fun collectBroadcastAddresses(): List<InetAddress> {
        val out = LinkedHashSet<InetAddress>()
        runCatching {
            val ifaces = NetworkInterface.getNetworkInterfaces()
            while (ifaces != null && ifaces.hasMoreElements()) {
                val nif = ifaces.nextElement()
                if (!nif.isUp || nif.isLoopback) continue
                for (ia in nif.interfaceAddresses) {
                    val addr = ia.address
                    val bcast = ia.broadcast
                    if (addr is Inet4Address && bcast != null) {
                        out.add(bcast)
                    }
                }
            }
        }
        runCatching { out.add(InetAddress.getByName("255.255.255.255")) }
        return out.toList()
    }

    private fun httpPeek(
        ep: PeerEndpoint,
        pin: String,
        deviceId: String,
        clientSeq: Long,
        clientPulledSeq: Long,
    ): PeekInfo {
        val url = "http://${ep.ip}:${ep.port}/api/sync/peek" +
            "?device_id=${urlEncode(deviceId)}&client_seq=$clientSeq&client_pulled_seq=$clientPulledSeq"
        val ts = (System.currentTimeMillis() / 1000L).toString()
        val sig = signPayload(pin, ts, ByteArray(0))

        val conn = (URL(url).openConnection() as HttpURLConnection).apply {
            requestMethod = "GET"
            connectTimeout = CONNECT_TIMEOUT_MS
            readTimeout = READ_TIMEOUT_MS
            setRequestProperty("X-QinShu-Ts", ts)
            setRequestProperty("X-QinShu-Sig", sig)
        }
        return try {
            val code = conn.responseCode
            if (code == 401) throw IllegalStateException("配对码不匹配")
            if (code != 200) throw IllegalStateException("HTTP $code")
            val body = conn.inputStream.bufferedReader(StandardCharsets.UTF_8).use { it.readText() }
            val obj = JSONObject(body)
            PeekInfo(
                serverId = obj.optString("server_id", ""),
                serverName = obj.optString("server_name", ep.ip),
                serverSeq = obj.optLong("server_seq", 0L),
                serverPulledSeq = obj.optLong("server_pulled_seq", 0L),
                hasDelta = obj.optBoolean("has_delta", false),
            )
        } finally {
            conn.disconnect()
        }
    }

    private fun httpPostDelta(ep: PeerEndpoint, pin: String, jsonBody: String): JSONObject {
        val url = "http://${ep.ip}:${ep.port}/api/sync/delta"
        val bytes = jsonBody.toByteArray(StandardCharsets.UTF_8)
        val ts = (System.currentTimeMillis() / 1000L).toString()
        val sig = signPayload(pin, ts, bytes)

        val conn = (URL(url).openConnection() as HttpURLConnection).apply {
            requestMethod = "POST"
            doOutput = true
            connectTimeout = CONNECT_TIMEOUT_MS
            readTimeout = 6000
            setRequestProperty("Content-Type", "application/json; charset=utf-8")
            setRequestProperty("X-QinShu-Ts", ts)
            setRequestProperty("X-QinShu-Sig", sig)
        }
        return try {
            OutputStreamWriter(conn.outputStream, StandardCharsets.UTF_8).use { it.write(jsonBody) }
            val code = conn.responseCode
            if (code == 401) throw IllegalStateException("配对码不匹配")
            if (code !in 200..299) throw IllegalStateException("HTTP $code")
            val text = conn.inputStream.bufferedReader(StandardCharsets.UTF_8).use { it.readText() }
            JSONObject(text)
        } finally {
            conn.disconnect()
        }
    }

    /**
     * 若当前处于 Wi-Fi / 有线局域网，返回系统分配的唯一 networkHandle（每次切网都会改变，零定位权限）；
     * 非局域网（如移动流量或断网）返回 null。
     */
    fun getActiveWifiHandle(context: Context): Long? {
        val cm = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return null
        val net = cm.activeNetwork ?: return null
        val caps = cm.getNetworkCapabilities(net) ?: return null
        val isLan = caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) ||
            caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
        return if (isLan) net.networkHandle else null
    }

    private fun groupHash(pin: String): String {
        val md = MessageDigest.getInstance("SHA-256")
        val digest = md.digest(("qinshu-lan:${pin.trim()}").toByteArray(StandardCharsets.UTF_8))
        return digest.take(8).joinToString("") { "%02x".format(it) }
    }

    private fun signPayload(pin: String, ts: String, body: ByteArray): String {
        val mac = Mac.getInstance("HmacSHA256")
        mac.init(SecretKeySpec(pin.trim().toByteArray(StandardCharsets.UTF_8), "HmacSHA256"))
        mac.update(ts.toByteArray(StandardCharsets.UTF_8))
        mac.update('\n'.code.toByte())
        mac.update(body)
        return mac.doFinal().joinToString("") { "%02x".format(it) }
    }

    private fun urlEncode(s: String): String =
        java.net.URLEncoder.encode(s, "UTF-8")
}
