#include <dlfcn.h>
#include <jni.h>
#include <stdint.h>
#include <stddef.h>
#include <string.h>
#include <android/log.h>

typedef uintptr_t (*mascot_new_fn)(const uint8_t *, size_t, uint8_t *);
typedef uintptr_t (*mascot_render_fn)(uintptr_t, const uint8_t *, size_t, uint8_t *, size_t, uint8_t *);
typedef void (*mascot_close_fn)(uintptr_t);

static mascot_new_fn fn_new = NULL;
static mascot_render_fn fn_render = NULL;
static mascot_close_fn fn_close = NULL;
static int initialized = 0;

static void ensure_loaded(void) {
    if (initialized) return;
    initialized = 1;
    void *lib = dlopen("libbot_mascot_ffi.so", RTLD_NOW);
    if (!lib) {
        __android_log_print(ANDROID_LOG_WARN, "CallosumMascot", "dlopen failed: %s", dlerror());
        return;
    }
    fn_new = (mascot_new_fn)dlsym(lib, "mascot_v1_new");
    fn_render = (mascot_render_fn)dlsym(lib, "mascot_v1_render");
    fn_close = (mascot_close_fn)dlsym(lib, "mascot_v1_close");
    if (!fn_new || !fn_render || !fn_close) {
        __android_log_print(ANDROID_LOG_WARN, "CallosumMascot", "missing mascot_v1 symbols");
        fn_new = NULL;
        fn_render = NULL;
        fn_close = NULL;
    }
}

JNIEXPORT jboolean JNICALL
Java_com_github_cheetahbyte_project_1callosum_apps_android_native_1_BotMascotNative_nativeAvailable(
        JNIEnv *env, jobject thiz) {
    (void)env;
    (void)thiz;
    ensure_loaded();
    return (fn_new != NULL && fn_render != NULL && fn_close != NULL) ? JNI_TRUE : JNI_FALSE;
}

JNIEXPORT jlong JNICALL
Java_com_github_cheetahbyte_project_1callosum_apps_android_native_1_BotMascotNative_nativeNew(
        JNIEnv *env, jobject thiz, jbyteArray optionsJson) {
    (void)thiz;
    ensure_loaded();
    if (!fn_new || !optionsJson) return 0;
    jsize len = (*env)->GetArrayLength(env, optionsJson);
    jbyte *bytes = (*env)->GetByteArrayElements(env, optionsJson, NULL);
    if (!bytes) return 0;
    uint8_t err[512];
    memset(err, 0, sizeof(err));
    uintptr_t handle = fn_new((const uint8_t *)bytes, (size_t)len, err);
    (*env)->ReleaseByteArrayElements(env, optionsJson, bytes, JNI_ABORT);
    if (handle == 0 && err[0] != 0) {
        __android_log_print(ANDROID_LOG_WARN, "CallosumMascot", "mascot_v1_new: %s", (const char *)err);
    }
    return (jlong)handle;
}

JNIEXPORT jboolean JNICALL
Java_com_github_cheetahbyte_project_1callosum_apps_android_native_1_BotMascotNative_nativeRender(
        JNIEnv *env, jobject thiz, jlong handle, jbyteArray frameJson, jbyteArray outPixels) {
    (void)thiz;
    ensure_loaded();
    if (!fn_render || handle == 0 || !frameJson || !outPixels) return JNI_FALSE;
    jsize frameLen = (*env)->GetArrayLength(env, frameJson);
    jsize outLen = (*env)->GetArrayLength(env, outPixels);
    jbyte *frameBytes = (*env)->GetByteArrayElements(env, frameJson, NULL);
    jbyte *outBytes = (*env)->GetByteArrayElements(env, outPixels, NULL);
    if (!frameBytes || !outBytes) {
        if (frameBytes) (*env)->ReleaseByteArrayElements(env, frameJson, frameBytes, JNI_ABORT);
        if (outBytes) (*env)->ReleaseByteArrayElements(env, outPixels, outBytes, JNI_ABORT);
        return JNI_FALSE;
    }
    uint8_t err[512];
    memset(err, 0, sizeof(err));
    uintptr_t ok = fn_render((uintptr_t)handle, (const uint8_t *)frameBytes, (size_t)frameLen,
                             (uint8_t *)outBytes, (size_t)outLen, err);
    (*env)->ReleaseByteArrayElements(env, frameJson, frameBytes, JNI_ABORT);
    (*env)->ReleaseByteArrayElements(env, outPixels, outBytes, ok == 1 ? 0 : JNI_ABORT);
    if (ok != 1 && err[0] != 0) {
        __android_log_print(ANDROID_LOG_WARN, "CallosumMascot", "mascot_v1_render: %s", (const char *)err);
    }
    return ok == 1 ? JNI_TRUE : JNI_FALSE;
}

JNIEXPORT void JNICALL
Java_com_github_cheetahbyte_project_1callosum_apps_android_native_1_BotMascotNative_nativeClose(
        JNIEnv *env, jobject thiz, jlong handle) {
    (void)env;
    (void)thiz;
    ensure_loaded();
    if (fn_close && handle != 0) {
        fn_close((uintptr_t)handle);
    }
}
