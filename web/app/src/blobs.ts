// The user area's URLs of an attachment and of a board's thumbnail, which an
// <img> fetches directly.
export const blobUrl = (id: string) => `/app/user/blobs/${encodeURIComponent(id)}`;
export const boardThumbUrl = (id: string) => `/app/user/boards/${encodeURIComponent(id)}/thumb.png`;
