#include <jni.h>
#include <stdlib.h>
#include "_cgo_export.h"

JNIEXPORT jstring JNICALL Java_app_harbor_vpn_Engine_call(
    JNIEnv *env, jclass cls, jstring op, jstring address, jstring key, jint port, jint peer) {
    const char *operation = (*env)->GetStringUTFChars(env, op, NULL);
    const char *network = (*env)->GetStringUTFChars(env, address, NULL);
    const char *secret = (*env)->GetStringUTFChars(env, key, NULL);
    char *result = HarborCall((char *)operation, (char *)network, (char *)secret, port, peer);
    (*env)->ReleaseStringUTFChars(env, op, operation);
    (*env)->ReleaseStringUTFChars(env, address, network);
    (*env)->ReleaseStringUTFChars(env, key, secret);
    jstring text = (*env)->NewStringUTF(env, result);
    free(result);
    return text;
}
