from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Mapping as _Mapping
from typing import Any as _Any, ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class SubscriptionStatus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SUBSCRIPTION_STATUS_UNSPECIFIED: _ClassVar[SubscriptionStatus]
    SUBSCRIPTION_STATUS_FREE: _ClassVar[SubscriptionStatus]
    SUBSCRIPTION_STATUS_TRIAL: _ClassVar[SubscriptionStatus]
    SUBSCRIPTION_STATUS_PRO: _ClassVar[SubscriptionStatus]
    SUBSCRIPTION_STATUS_CANCELLED: _ClassVar[SubscriptionStatus]
    SUBSCRIPTION_STATUS_EXPIRED: _ClassVar[SubscriptionStatus]
    SUBSCRIPTION_STATUS_UNSPECIFIED: SubscriptionStatus
    SUBSCRIPTION_STATUS_FREE: SubscriptionStatus
    SUBSCRIPTION_STATUS_TRIAL: SubscriptionStatus
    SUBSCRIPTION_STATUS_PRO: SubscriptionStatus
    SUBSCRIPTION_STATUS_CANCELLED: SubscriptionStatus
    SUBSCRIPTION_STATUS_EXPIRED: SubscriptionStatus

class UserSummary(_message.Message):
    __slots__ = ("id", "firebase_id", "email", "first_name", "last_name", "stripe_customer_id", "subscription_status")
    ID_FIELD_NUMBER: _ClassVar[int]
    FIREBASE_ID_FIELD_NUMBER: _ClassVar[int]
    EMAIL_FIELD_NUMBER: _ClassVar[int]
    FIRST_NAME_FIELD_NUMBER: _ClassVar[int]
    LAST_NAME_FIELD_NUMBER: _ClassVar[int]
    STRIPE_CUSTOMER_ID_FIELD_NUMBER: _ClassVar[int]
    SUBSCRIPTION_STATUS_FIELD_NUMBER: _ClassVar[int]
    id: int
    firebase_id: str
    email: str
    first_name: str
    last_name: str
    stripe_customer_id: str
    subscription_status: SubscriptionStatus
    def __init__(self, id: _Optional[int] = ..., firebase_id: _Optional[str] = ..., email: _Optional[str] = ..., first_name: _Optional[str] = ..., last_name: _Optional[str] = ..., stripe_customer_id: _Optional[str] = ..., subscription_status: _Optional[_Union[SubscriptionStatus, str]] = ...) -> None: ...

class GetUserByIdRequest(_message.Message):
    __slots__ = ("user_id",)
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    user_id: int
    def __init__(self, user_id: _Optional[int] = ...) -> None: ...

class GetUserByIdResponse(_message.Message):
    __slots__ = ("user",)
    USER_FIELD_NUMBER: _ClassVar[int]
    user: UserSummary
    def __init__(self, user: _Optional[_Union[UserSummary, _Mapping[_Any, _Any]]] = ...) -> None: ...

class GetUserByFirebaseIdRequest(_message.Message):
    __slots__ = ("firebase_id",)
    FIREBASE_ID_FIELD_NUMBER: _ClassVar[int]
    firebase_id: str
    def __init__(self, firebase_id: _Optional[str] = ...) -> None: ...

class GetUserByFirebaseIdResponse(_message.Message):
    __slots__ = ("user",)
    USER_FIELD_NUMBER: _ClassVar[int]
    user: UserSummary
    def __init__(self, user: _Optional[_Union[UserSummary, _Mapping[_Any, _Any]]] = ...) -> None: ...

class GetUserByStripeCustomerIdRequest(_message.Message):
    __slots__ = ("stripe_customer_id",)
    STRIPE_CUSTOMER_ID_FIELD_NUMBER: _ClassVar[int]
    stripe_customer_id: str
    def __init__(self, stripe_customer_id: _Optional[str] = ...) -> None: ...

class GetUserByStripeCustomerIdResponse(_message.Message):
    __slots__ = ("user",)
    USER_FIELD_NUMBER: _ClassVar[int]
    user: UserSummary
    def __init__(self, user: _Optional[_Union[UserSummary, _Mapping[_Any, _Any]]] = ...) -> None: ...
