package org.slopewatch.node

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import java.security.KeyStore

class Settings(context: Context) {
    private val prefs = context.getSharedPreferences("station",Context.MODE_PRIVATE)
    fun read() = with(prefs) {
        Config(getString("node","android-01")!!,getString("host","")!!,getInt("port",8883),
            getString("user","")!!,getString("prefix",Config().prefix)!!,getBoolean("portable",false),
            getInt("hz",100),getInt("location",-1),getBoolean("publish",false),getBoolean("awake",true))
    }

    private fun key(): SecretKey {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        return store.getKey("broker",null) as? SecretKey ?: KeyGenerator.getInstance("AES","AndroidKeyStore").run {
            init(KeyGenParameterSpec.Builder("broker",KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes("GCM").setEncryptionPaddings("NoPadding").build())
            generateKey()
        }
    }

    fun password(): String {
        val bytes = Base64.decode(prefs.getString("secret",null) ?: return "",Base64.NO_WRAP)
        return Cipher.getInstance("AES/GCM/NoPadding").run {
            init(Cipher.DECRYPT_MODE,key(),GCMParameterSpec(128,bytes,0,12))
            String(doFinal(bytes,12,bytes.size-12),Charsets.UTF_8)
        }
    }

    fun save(c: Config, password: String, clear: Boolean) {
        val previous = read()
        val edit = prefs.edit()
        if (clear || c.host != previous.host || c.port != previous.port || c.user != previous.user)
            edit.remove("secret")
        if (!clear && password.isNotEmpty()) {
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.ENCRYPT_MODE,key())
            edit.putString("secret",Base64.encodeToString(cipher.iv+cipher.doFinal(password.toByteArray()),Base64.NO_WRAP))
        }
        edit.putString("node",c.node).putString("host",c.host).putInt("port",c.port)
            .putString("user",c.user).putString("prefix",c.prefix).putBoolean("portable",c.portable)
            .putInt("hz",c.hz).putInt("location",c.location).putBoolean("publish",c.publishPosition)
            .putBoolean("awake",c.awake).apply()
    }
}
