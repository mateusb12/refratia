import contract from './contracts/upload-contract.json' with { type: 'json' }

// Exam documents accepted for upload: upload-contract.json mirrors backend shared/upload AllowedTypes and MaxFileSize
// (upload.TestFrontendContractMatches fails when they drift).
export const UPLOAD_CONTENT_TYPES: Record<string, string> = contract.uploadContentTypes
export const UPLOAD_ACCEPT = Object.keys(UPLOAD_CONTENT_TYPES).map((extension) => `.${extension}`).join(',')
export const MAX_UPLOAD_MB = contract.maxUploadBytes / (1 << 20)
