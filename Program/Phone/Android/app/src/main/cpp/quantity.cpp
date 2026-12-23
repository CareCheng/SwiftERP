#include <jni.h>
#include <cstdint>
#include <string>
#include <string_view>

namespace {
constexpr std::int64_t scale = 1000;
constexpr std::int64_t max_movement = 1'000'000'000'000;

std::int64_t parse(std::string_view input) {
    if (input.empty()) return 0;
    std::int64_t whole = 0;
    std::int64_t fraction = 0;
    int whole_digits = 0;
    int fraction_digits = 0;
    bool decimal = false;
    for (char byte : input) {
        if (byte == '.' && !decimal && whole_digits > 0) {
            decimal = true;
            continue;
        }
        if (byte < '0' || byte > '9') return 0;
        const auto digit = static_cast<std::int64_t>(byte - '0');
        if (decimal) {
            if (++fraction_digits > 3) return 0;
            fraction = fraction * 10 + digit;
        } else {
            if (++whole_digits > 10) return 0;
            whole = whole * 10 + digit;
        }
    }
    if (decimal && fraction_digits == 0) return 0;
    while (fraction_digits++ < 3) fraction *= 10;
    const auto result = whole * scale + fraction;
    return result <= max_movement ? result : 0;
}

std::string format(std::int64_t units) {
    const auto abs = units < 0 ? -units : units;
    auto result = (units < 0 ? "-" : "") + std::to_string(abs / scale);
    if (const auto fraction = abs % scale; fraction != 0) {
        auto decimal = std::to_string(fraction + scale).substr(1);
        while (decimal.back() == '0') decimal.pop_back();
        result += "." + decimal;
    }
    return result;
}
}

extern "C" JNIEXPORT jlong JNICALL
Java_com_swifterp_android_NativeQuantity_parse(JNIEnv* env, jobject, jstring value) {
    if (value == nullptr || env->GetStringUTFLength(value) > 14) return 0;
    const char* bytes = env->GetStringUTFChars(value, nullptr);
    if (bytes == nullptr) return 0;
    const auto result = parse(bytes);
    env->ReleaseStringUTFChars(value, bytes);
    return result;
}

extern "C" JNIEXPORT jstring JNICALL
Java_com_swifterp_android_NativeQuantity_format(JNIEnv* env, jobject, jlong units) {
    if (units < -max_movement || units > max_movement) return nullptr;
    const auto result = format(units);
    return env->NewStringUTF(result.c_str());
}
