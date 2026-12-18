package app.museng.chat

import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder

class ApiException(val status: Int, message: String) : Exception(message)

class Api(var base: String, var token: String) {
    fun request(
        method: String,
        path: String,
        body: JSONObject? = null,
        raw: ByteArray? = null,
        contentType: String = "application/json"
    ): JSONObject {
        val actual = if (method == "PATCH") "POST" else method
        val conn = URL(base + path).openConnection() as HttpURLConnection
        conn.requestMethod = actual
        conn.connectTimeout = 15000
        conn.readTimeout = 30000
        if (method == "PATCH") conn.setRequestProperty("X-HTTP-Method-Override", "PATCH")
        if (token.isNotEmpty()) conn.setRequestProperty("Authorization", "Bearer $token")
        if (raw != null) {
            conn.doOutput = true
            conn.setRequestProperty("Content-Type", contentType)
            conn.setFixedLengthStreamingMode(raw.size)
            conn.outputStream.use { it.write(raw) }
        } else if (body != null) {
            conn.doOutput = true
            conn.setRequestProperty("Content-Type", "application/json")
            conn.outputStream.use { it.write(body.toString().toByteArray(Charsets.UTF_8)) }
        }
        val code = conn.responseCode
        val stream = if (code >= 400) conn.errorStream else conn.inputStream
        val text = stream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() } ?: ""
        if (code >= 400) {
            val message = try {
                JSONObject(text).optString("error", "HTTP $code")
            } catch (e: Exception) {
                "HTTP $code"
            }
            throw ApiException(code, message)
        }
        return if (text.isBlank()) JSONObject() else JSONObject(text)
    }
}

fun enc(value: String): String = URLEncoder.encode(value, "UTF-8")

data class Member(
    val id: Long,
    val name: String,
    val role: String,
    val online: Boolean,
    val lastSeen: Long
) {
    val isAdmin: Boolean get() = role == "admin"
}

fun parseMember(o: JSONObject) = Member(
    id = o.optLong("id"),
    name = o.optString("name"),
    role = o.optString("role", "member"),
    online = o.optBoolean("online", false),
    lastSeen = o.optLong("last_seen")
)

data class Room(
    val id: Long,
    val name: String,
    val topic: String,
    val unread: Int,
    val lastId: Long
)

fun parseRoom(o: JSONObject) = Room(
    id = o.optLong("id"),
    name = o.optString("name"),
    topic = o.optString("topic"),
    unread = o.optInt("unread"),
    lastId = o.optLong("last_id")
)

data class FileInfo(
    val id: Long,
    val name: String,
    val mime: String,
    val size: Long
)

fun parseFile(o: JSONObject) = FileInfo(
    id = o.optLong("id"),
    name = o.optString("name"),
    mime = o.optString("mime", "application/octet-stream"),
    size = o.optLong("size")
)

data class ChatMessage(
    val id: Long,
    val roomId: Long,
    val memberId: Long,
    val sender: String,
    val body: String,
    val replyId: Long,
    val createdAt: Long,
    val editedAt: Long,
    val reactions: Map<String, List<Long>>,
    val file: FileInfo?
)

fun parseMessage(o: JSONObject): ChatMessage {
    val reactions = LinkedHashMap<String, List<Long>>()
    val obj = o.optJSONObject("reactions")
    if (obj != null) {
        val keys = obj.keys()
        while (keys.hasNext()) {
            val emoji = keys.next()
            val arr = obj.optJSONArray(emoji) ?: JSONArray()
            val ids = ArrayList<Long>()
            for (i in 0 until arr.length()) ids.add(arr.optLong(i))
            reactions[emoji] = ids
        }
    }
    val fileObj = o.optJSONObject("file")
    return ChatMessage(
        id = o.optLong("id"),
        roomId = o.optLong("room_id"),
        memberId = o.optLong("member_id"),
        sender = o.optString("sender"),
        body = o.optString("body"),
        replyId = o.optLong("reply_id"),
        createdAt = o.optLong("created_at"),
        editedAt = o.optLong("edited_at"),
        reactions = reactions,
        file = if (fileObj != null) parseFile(fileObj) else null
    )
}

fun parseMessages(o: JSONObject): List<ChatMessage> {
    val arr = o.optJSONArray("messages") ?: JSONArray()
    val list = ArrayList<ChatMessage>()
    for (i in 0 until arr.length()) {
        val item = arr.optJSONObject(i)
        if (item != null) list.add(parseMessage(item))
    }
    return list
}
