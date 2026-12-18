#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
SDK="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-/usr/lib/android-sdk}}"
BUILD_TOOLS="$(find "$SDK/build-tools" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | sort -V | tail -1)"
PLATFORM_JAR="$(find "$SDK" -maxdepth 4 -type f -path '*/platforms/android-*/android.jar' 2>/dev/null | sort -V | tail -1)"
OUT="${OUT:-$(cd "$ROOT/.." && pwd)/build/android}"

if [ -z "$BUILD_TOOLS" ] || [ -z "$PLATFORM_JAR" ]; then
  echo "Android SDK build-tools dan platform tidak ditemukan" >&2
  exit 1
fi

KOTLINC="${KOTLINC:-}"
if [ -z "$KOTLINC" ] && [ -n "${KOTLIN_HOME:-}" ]; then
  KOTLINC="$KOTLIN_HOME/bin/kotlinc"
fi
if [ -z "$KOTLINC" ]; then
  KOTLINC="$(command -v kotlinc || true)"
fi
if [ -z "$KOTLINC" ] || [ ! -x "$KOTLINC" ]; then
  echo "kotlinc tidak ditemukan; set KOTLIN_HOME atau KOTLINC" >&2
  exit 1
fi
KOTLIN_STDLIB="${KOTLIN_STDLIB:-$(cd "$(dirname "$KOTLINC")/.." && pwd)/lib/kotlin-stdlib.jar}"

AAPT2="${AAPT2:-$(command -v aapt2 || echo "$BUILD_TOOLS/aapt2")}"
D8="${D8:-$(command -v d8 || echo "$BUILD_TOOLS/d8")}"
ZIPALIGN="${ZIPALIGN:-$(command -v zipalign || echo "$BUILD_TOOLS/zipalign")}"
APKSIGNER="${APKSIGNER:-$(command -v apksigner || echo "$BUILD_TOOLS/apksigner")}"
JAR="${JAR:-$(command -v jar || true)}"

rm -rf "$OUT"
mkdir -p "$OUT/classes" "$OUT/gen" "$OUT/dex"

"$AAPT2" compile --dir "$ROOT/res" -o "$OUT/res.zip"
"$AAPT2" link -o "$OUT/base.apk" -I "$PLATFORM_JAR" --manifest "$ROOT/AndroidManifest.xml" \
  --min-sdk-version 21 --target-sdk-version 34 --version-code 1 --version-name 1.0.0 \
  --java "$OUT/gen" "$OUT/res.zip"
"$KOTLINC" -jvm-target 1.8 -no-reflect -classpath "$PLATFORM_JAR" -d "$OUT/classes" \
  "$ROOT/src/app/museng/chat/Api.kt" "$ROOT/src/app/museng/chat/MainActivity.kt"
"$JAR" --create --file "$OUT/app.jar" -C "$OUT/classes" .
if ! "$D8" --lib "$PLATFORM_JAR" --min-api 21 --output "$OUT/dex" "$OUT/app.jar" "$KOTLIN_STDLIB" >"$OUT/d8.log" 2>&1; then
  tail -40 "$OUT/d8.log" >&2
  exit 1
fi
for dex in "$OUT"/dex/classes*.dex; do
  "$JAR" --update --file "$OUT/base.apk" -C "$OUT/dex" "$(basename "$dex")"
done
"$ZIPALIGN" -f 4 "$OUT/base.apk" "$OUT/aligned.apk"

if [ ! -f "$OUT/debug.keystore" ]; then
  keytool -genkeypair -keystore "$OUT/debug.keystore" -storepass android -alias androiddebugkey \
    -keypass android -keyalg RSA -keysize 2048 -validity 10000 -dname "CN=museng" >/dev/null 2>&1
fi
"$APKSIGNER" sign --ks "$OUT/debug.keystore" --ks-pass pass:android --key-pass pass:android \
  --out "$OUT/museng.apk" "$OUT/aligned.apk"
echo "APK universal Kotlin tanpa native lib (ARM 32/64-bit): $OUT/museng.apk"
