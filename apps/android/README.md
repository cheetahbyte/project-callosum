# Callosum for Android

Material 3 Expressive (M3E) Android client for a paired Callosum computer, built with [MyGo](https://github.com/egoist/mygo) and Jetpack Compose.

It shares the Go phone core in `apps/ios/phone` (pairing, pinned TLS, SSE streaming, questions, and state) and renders the UI in Kotlin with `MaterialExpressiveTheme`, dynamic color, spring motion (`MotionScheme.expressive()`), segmented list containers, wavy progress indicators, and expressive chat bubbles.

## Build

Needs Go, Java 17+, and the Android SDK with NDK (`ANDROID_HOME`).

```sh
apps/android/build.sh            # builds arm64 + amd64 APK and AAB
apps/android/build.sh arm64      # single ABI (faster)
apps/android/build.sh arm64 --debug
```

Artifacts are written to `apps/android/.build/dist/android/` (`callosum-<version>.apk` and `callosum-<version>.aab`).

## Install

```sh
adb install -r apps/android/.build/dist/android/callosum-0.1.0.apk
```

## Pair

On the computer running Callosum:

```sh
callosum host serve --listen 100.x.y.z:8443
callosum device invite android
```

Copy the invitation and tap **Paste invitation** (or enter it manually) in the Android app.
