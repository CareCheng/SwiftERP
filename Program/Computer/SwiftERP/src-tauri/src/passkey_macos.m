#import <AppKit/AppKit.h>
#import <AuthenticationServices/AuthenticationServices.h>
#include <stdbool.h>

typedef void (*Reply)(void *, const char *, const char *);

static NSData *decode(NSString *value) {
    if (![value isKindOfClass:NSString.class]) return nil;
    NSString *base64 = [[value stringByReplacingOccurrencesOfString:@"-" withString:@"+"] stringByReplacingOccurrencesOfString:@"_" withString:@"/"];
    NSString *padded = [base64 stringByPaddingToLength:(base64.length + 3) / 4 * 4 withString:@"=" startingAtIndex:0];
    return [[NSData alloc] initWithBase64EncodedString:padded options:0];
}

static NSString *encode(NSData *value) {
    NSString *base64 = [value base64EncodedStringWithOptions:0];
    return [[[base64 stringByReplacingOccurrencesOfString:@"+" withString:@"-"] stringByReplacingOccurrencesOfString:@"/" withString:@"_"]
        stringByReplacingOccurrencesOfString:@"=" withString:@""];
}

API_AVAILABLE(macos(13.0))
@interface SwiftERPPasskeyPrompt : NSObject <ASAuthorizationControllerDelegate, ASAuthorizationControllerPresentationContextProviding>
@property (nonatomic, strong) NSWindow *window;
@property (nonatomic, strong) ASAuthorizationController *controller;
@property (nonatomic, strong) SwiftERPPasskeyPrompt *pending;
@property (nonatomic) void *context;
@property (nonatomic) Reply reply;
@end

@implementation SwiftERPPasskeyPrompt
- (ASPresentationAnchor)presentationAnchorForAuthorizationController:(ASAuthorizationController *)controller {
    return self.window;
}

- (void)complete:(NSDictionary *)response error:(NSString *)error {
    NSData *encoded = response ? [NSJSONSerialization dataWithJSONObject:response options:0 error:NULL] : nil;
    NSString *json = encoded ? [[NSString alloc] initWithData:encoded encoding:NSUTF8StringEncoding] : nil;
    self.reply(self.context, json.UTF8String, error.UTF8String);
    self.controller = nil;
    self.pending = nil;
}

- (void)authorizationController:(ASAuthorizationController *)controller didCompleteWithAuthorization:(ASAuthorization *)authorization {
    id<ASAuthorizationCredential> credential = authorization.credential;
    NSString *identifier = nil;
    NSDictionary *response = nil;
    if ([credential isKindOfClass:ASAuthorizationPlatformPublicKeyCredentialRegistration.class]) {
        ASAuthorizationPlatformPublicKeyCredentialRegistration *result = credential;
        identifier = encode(result.credentialID);
        if (result.rawAttestationObject) response = @{@"clientDataJSON":encode(result.rawClientDataJSON), @"attestationObject":encode(result.rawAttestationObject)};
    } else if ([credential isKindOfClass:ASAuthorizationPlatformPublicKeyCredentialAssertion.class]) {
        ASAuthorizationPlatformPublicKeyCredentialAssertion *result = credential;
        identifier = encode(result.credentialID);
        response = @{@"clientDataJSON":encode(result.rawClientDataJSON), @"authenticatorData":encode(result.rawAuthenticatorData),
            @"signature":encode(result.signature), @"userHandle":encode(result.userID) ?: @""};
    }
    if (!identifier || !response) { [self complete:nil error:@"系统未返回有效的 Passkey"]; return; }
    [self complete:@{@"id":identifier, @"rawId":identifier, @"type":@"public-key",
        @"response":response, @"clientExtensionResults":@{}} error:NULL];
}

- (void)authorizationController:(ASAuthorizationController *)controller didCompleteWithError:(NSError *)error {
    [self complete:nil error:error.localizedDescription];
}
@end

bool swifterp_passkey_available(void) {
    if (@available(macOS 13.0, *)) return true;
    return false;
}

void swifterp_macos_passkey(void *parent, const char *json, bool create, void *context, Reply complete) {
    if (@available(macOS 13.0, *)) {
        NSData *data = [[NSString stringWithUTF8String:json] dataUsingEncoding:NSUTF8StringEncoding];
        NSDictionary *options = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        NSString *rp = create ? options[@"rp"][@"id"] : options[@"rpId"];
        NSData *challenge = decode(options[@"challenge"]);
        if (!rp.length || !challenge.length) { complete(context, NULL, "Passkey 参数无效"); return; }
        ASAuthorizationPlatformPublicKeyCredentialProvider *provider =
            [[ASAuthorizationPlatformPublicKeyCredentialProvider alloc] initWithRelyingPartyIdentifier:rp];
        ASAuthorizationRequest *request;
        if (create) {
            NSData *userID = decode(options[@"user"][@"id"]);
            if (!userID.length) { complete(context, NULL, "账户标识无效"); return; }
            ASAuthorizationPlatformPublicKeyCredentialRegistrationRequest *registration =
                [provider createCredentialRegistrationRequestWithChallenge:challenge name:options[@"user"][@"name"] userID:userID];
            registration.userVerificationPreference = ASAuthorizationPublicKeyCredentialUserVerificationPreferenceRequired;
            request = registration;
        } else {
            ASAuthorizationPlatformPublicKeyCredentialAssertionRequest *assertion =
                [provider createCredentialAssertionRequestWithChallenge:challenge];
            assertion.userVerificationPreference = ASAuthorizationPublicKeyCredentialUserVerificationPreferenceRequired;
            NSMutableArray *allowed = [NSMutableArray array];
            for (NSDictionary *item in options[@"allowCredentials"]) {
                NSData *identifier = decode(item[@"id"]);
                if (identifier) [allowed addObject:[[ASAuthorizationPlatformPublicKeyCredentialDescriptor alloc] initWithCredentialID:identifier]];
            }
            assertion.allowedCredentials = allowed;
            request = assertion;
        }
        SwiftERPPasskeyPrompt *prompt = [SwiftERPPasskeyPrompt new];
        prompt.reply = complete;
        prompt.context = context;
        prompt.window = (__bridge NSWindow *)parent;
        prompt.pending = prompt;
        prompt.controller = [[ASAuthorizationController alloc] initWithAuthorizationRequests:@[request]];
        prompt.controller.delegate = prompt;
        prompt.controller.presentationContextProvider = prompt;
        [prompt.controller performRequests];
    } else { complete(context, NULL, "当前 macOS 版本没有系统 Passkey 接口"); }
}
