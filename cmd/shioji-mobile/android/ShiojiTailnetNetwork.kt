package dev.mygo

import android.net.ConnectivityManager
import android.net.Network
import android.net.LinkProperties
import android.os.Handler
import android.os.HandlerThread
import org.json.JSONArray
import org.json.JSONObject
import java.net.NetworkInterface

internal class ShiojiTailnetNetwork : ConnectivityManager.NetworkCallback() {
    private val manager = requireNotNull(PluginHost.context.getSystemService(ConnectivityManager::class.java))
    private var sequence = 0L
    private var last = ""

    fun start() {
        val thread = HandlerThread("ShiojiConnectivity").apply { start() }
        val handler = Handler(thread.looper)
        manager.registerDefaultNetworkCallback(this, handler)
        handler.post { publish() }
    }

    override fun onAvailable(network: Network) = publish()
    override fun onLost(network: Network) = publish()
    override fun onLinkPropertiesChanged(network: Network, props: LinkProperties) = publish()

    private fun publish() {
        val active = manager.activeNetwork
        val links = active?.let { manager.getLinkProperties(it) }
        val interfaces = JSONArray()
        @Suppress("DEPRECATION")
        for (network in manager.allNetworks) {
            val p = manager.getLinkProperties(network) ?: continue
            val name = p.interfaceName ?: continue
            val index = runCatching { NetworkInterface.getByName(name)?.index }.getOrNull() ?: continue
            val addresses = p.linkAddresses.mapNotNull {
                it.address.hostAddress?.substringBefore('%')?.plus("/${it.prefixLength}")
            }
            interfaces.put(JSONObject().put("name", name).put("index", index)
                .put("mtu", p.mtu).put("addresses", JSONArray(addresses)))
        }
        val state = JSONObject().put("network", active?.networkHandle)
            .put("interfaces", interfaces).put("route", links?.interfaceName)
            .put("gateway", links?.routes?.firstOrNull { it.isDefaultRoute && it.hasGateway() }?.gateway?.hostAddress)
        if (state.toString() == last) return
        last = state.toString()
        PluginHost.emit("shiojiUIKit", "networkSnapshot", state.put("sequence", ++sequence))
    }
}
