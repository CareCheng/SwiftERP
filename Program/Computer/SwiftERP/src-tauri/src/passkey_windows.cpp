#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <webauthn.h>
#include <vector>

namespace {
struct Library {
    HMODULE module = LoadLibraryExW(L"webauthn.dll", nullptr, LOAD_LIBRARY_SEARCH_SYSTEM32);
    ~Library() { if (module) FreeLibrary(module); }
    template<class T> T get(const char* name) const {
        return module ? reinterpret_cast<T>(GetProcAddress(module, name)) : nullptr;
    }
};
struct Bytes { const BYTE* data; DWORD size; };
struct Request {
    HWND parent;
    bool create;
    LPCWSTR rp_id, rp_name;
    Bytes user_id;
    LPCWSTR username, display_name;
    Bytes client_data;
    const LONG* algorithms;
    DWORD algorithm_count;
    const Bytes* credentials;
    DWORD credential_count;
};
struct Response {
    Bytes id, authenticator, signature, user, attestation;
};
using Complete = void(*)(void*, Response*);
}

extern "C" bool swifterp_passkey_available() {
    Library library;
    auto version = library.get<decltype(&WebAuthNGetApiVersionNumber)>("WebAuthNGetApiVersionNumber");
    return version && version() >= 1;
}

extern "C" HRESULT swifterp_windows_passkey(const Request* input, void* context, Complete complete) {
    Library library;
    std::vector<WEBAUTHN_CREDENTIAL> credentials;
    for (DWORD i = 0; i < input->credential_count; ++i) {
        const auto id = input->credentials[i];
        credentials.push_back({WEBAUTHN_CREDENTIAL_CURRENT_VERSION, id.size, const_cast<PBYTE>(id.data), WEBAUTHN_CREDENTIAL_TYPE_PUBLIC_KEY});
    }
    WEBAUTHN_CLIENT_DATA data{WEBAUTHN_CLIENT_DATA_CURRENT_VERSION, input->client_data.size,
        const_cast<PBYTE>(input->client_data.data), WEBAUTHN_HASH_ALGORITHM_SHA_256};
    if (input->create) {
        auto create = library.get<decltype(&WebAuthNAuthenticatorMakeCredential)>("WebAuthNAuthenticatorMakeCredential");
        auto free = library.get<decltype(&WebAuthNFreeCredentialAttestation)>("WebAuthNFreeCredentialAttestation");
        if (!create || !free) return E_NOTIMPL;
        WEBAUTHN_RP_ENTITY_INFORMATION rp{WEBAUTHN_RP_ENTITY_INFORMATION_CURRENT_VERSION, input->rp_id, input->rp_name, nullptr};
        WEBAUTHN_USER_ENTITY_INFORMATION user{WEBAUTHN_USER_ENTITY_INFORMATION_CURRENT_VERSION, input->user_id.size,
            const_cast<PBYTE>(input->user_id.data), input->username, nullptr, input->display_name};
        std::vector<WEBAUTHN_COSE_CREDENTIAL_PARAMETER> algorithms;
        for (DWORD i = 0; i < input->algorithm_count; ++i) {
            algorithms.push_back({WEBAUTHN_COSE_CREDENTIAL_PARAMETER_CURRENT_VERSION, WEBAUTHN_CREDENTIAL_TYPE_PUBLIC_KEY, input->algorithms[i]});
        }
        WEBAUTHN_COSE_CREDENTIAL_PARAMETERS parameters{static_cast<DWORD>(algorithms.size()), algorithms.data()};
        WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS options{};
        options.dwVersion = WEBAUTHN_AUTHENTICATOR_MAKE_CREDENTIAL_OPTIONS_VERSION_1;
        options.dwTimeoutMilliseconds = 120000;
        options.bRequireResidentKey = TRUE;
        options.dwUserVerificationRequirement = WEBAUTHN_USER_VERIFICATION_REQUIREMENT_REQUIRED;
        options.dwAttestationConveyancePreference = WEBAUTHN_ATTESTATION_CONVEYANCE_PREFERENCE_NONE;
        options.CredentialList = {static_cast<DWORD>(credentials.size()), credentials.data()};
        PWEBAUTHN_CREDENTIAL_ATTESTATION result = nullptr;
        HRESULT status = create(input->parent, &rp, &user, &parameters, &data, &options, &result);
        if (SUCCEEDED(status) && result) {
            Response response{{result->pbCredentialId, result->cbCredentialId}, {}, {}, {},
                {result->pbAttestationObject, result->cbAttestationObject}};
            complete(context, &response);
            free(result);
        }
        return status;
    }
    auto get = library.get<decltype(&WebAuthNAuthenticatorGetAssertion)>("WebAuthNAuthenticatorGetAssertion");
    auto free = library.get<decltype(&WebAuthNFreeAssertion)>("WebAuthNFreeAssertion");
    if (!get || !free) return E_NOTIMPL;
    WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS options{};
    options.dwVersion = WEBAUTHN_AUTHENTICATOR_GET_ASSERTION_OPTIONS_VERSION_1;
    options.dwTimeoutMilliseconds = 120000;
    options.dwUserVerificationRequirement = WEBAUTHN_USER_VERIFICATION_REQUIREMENT_REQUIRED;
    options.CredentialList = {static_cast<DWORD>(credentials.size()), credentials.data()};
    PWEBAUTHN_ASSERTION result = nullptr;
    HRESULT status = get(input->parent, input->rp_id, &data, &options, &result);
    if (SUCCEEDED(status) && result) {
        Response response{{result->Credential.pbId, result->Credential.cbId},
            {result->pbAuthenticatorData, result->cbAuthenticatorData}, {result->pbSignature, result->cbSignature},
            {result->pbUserId, result->cbUserId}, {}};
        complete(context, &response);
        free(result);
    }
    return status;
}
